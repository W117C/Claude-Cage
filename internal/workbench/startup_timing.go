package workbench

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"al.essio.dev/pkg/shellescape"
	"github.com/Lee-xeo/Claude-Cage/internal/diagnostics"
)

// The guest orchestration has two clock domains, so its stages are recorded
// separately and never added to each other.
//
//   - host: the workbench process, from the moment a start is accepted to
//     the moment the environment is ready.
//   - guest: the guest's own monotonic clock, from the moment its start
//     script ran to the moment its services were ready.
//
// A host stage and a guest stage never share a total: the two clocks have
// different epochs and the guest's clock does not exist on the host.
const (
	startupDomainHost  = "host"
	startupDomainGuest = "guest"
)

// startupStage is one measured stage of a start or a setup.
type startupStage struct {
	Name   string `json:"name"`
	Domain string `json:"domain"`
	// DeltaMS is the time the stage itself took.
	DeltaMS int64 `json:"delta_ms"`
	// TotalMS is the time since the start of the domain the stage belongs
	// to.
	TotalMS int64 `json:"total_ms"`
}

// traceTimelineView matches the F3 trace timeline contract exposed behind
// CAGE_PROFILE. It describes only the most recent task_start attempt.
type traceTimelineView struct {
	Task     string                         `json:"task"`
	Outcome  string                         `json:"outcome,omitempty"`
	TotalMS  int64                          `json:"total_ms"`
	Segments []traceTimelineSegment         `json:"segments"`
	Children map[string][]traceTimelineItem `json:"children,omitempty"`
}

type traceTimelineSegment struct {
	Key    string `json:"key"`
	Label  string `json:"label"`
	MS     int64  `json:"ms"`
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
}

type traceTimelineItem struct {
	Name   string `json:"name"`
	MS     int64  `json:"ms"`
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
}

type traceSegmentSpec struct {
	key   string
	label string
}

var orderedTraceSegments = []traceSegmentSpec{
	{key: "vm_to_ready", label: "VM 启动 → 就绪"},
	{key: "plugin_connect", label: "插件 connect"},
	{key: "finish", label: "收尾"},
}

func classifyTimelineStatus(err error) string {
	if err == nil {
		return "ok"
	}
	if errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), context.DeadlineExceeded.Error()) {
		return "timeout"
	}
	return "failed"
}

func timelineErrorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func trimPluginErrorPrefix(name string, err error) string {
	if err == nil {
		return ""
	}
	text := err.Error()
	if name != "" {
		text = strings.TrimPrefix(text, "plugin "+name+": ")
		text = strings.TrimPrefix(text, name+": ")
	}
	return text
}

// startupTiming holds the stages of one start. A new measurement replaces
// the previous one, so the table always describes the most recent attempt.
type startupTiming struct {
	mu            sync.Mutex
	origin        time.Time
	lastHost      time.Time
	segmentOrigin time.Time
	finishedAt    time.Time
	outcome       string
	measured      []startupStage
	segments      []traceTimelineSegment
	pluginItems   map[string]traceTimelineItem
}

// startStartupTiming begins a host-side measurement.
func startStartupTiming() *startupTiming {
	now := time.Now()
	return &startupTiming{origin: now, lastHost: now, segmentOrigin: now}
}

func (t *startupTiming) hasSegmentLocked(key string) bool {
	for _, seg := range t.segments {
		if seg.Key == key {
			return true
		}
	}
	return false
}

func (t *startupTiming) completeSegmentLocked(key, label string, at time.Time, err error) {
	if t.hasSegmentLocked(key) {
		return
	}
	ms := at.Sub(t.segmentOrigin).Milliseconds()
	if ms < 0 {
		ms = 0
	}
	t.segments = append(t.segments, traceTimelineSegment{
		Key:    key,
		Label:  label,
		MS:     ms,
		Status: classifyTimelineStatus(err),
		Error:  timelineErrorText(err),
	})
	t.segmentOrigin = at
}

func (t *startupTiming) completeSegmentAt(key, label string, at time.Time, err error) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.completeSegmentLocked(key, label, at, err)
}

func (t *startupTiming) completeSegment(key, label string, err error) {
	t.completeSegmentAt(key, label, time.Now(), err)
}

func (t *startupTiming) finishTask(err error) {
	if t == nil {
		return
	}
	now := time.Now()
	t.mu.Lock()
	defer t.mu.Unlock()
	if err == nil {
		if t.hasSegmentLocked("vm_to_ready") && t.hasSegmentLocked("plugin_connect") && !t.hasSegmentLocked("finish") {
			t.completeSegmentLocked("finish", "收尾", now, nil)
		}
		t.outcome = "completed"
		t.finishedAt = now
		return
	}
	for _, spec := range orderedTraceSegments {
		if !t.hasSegmentLocked(spec.key) {
			t.completeSegmentLocked(spec.key, spec.label, now, err)
			break
		}
	}
	t.outcome = "failed"
	t.finishedAt = now
}

func (t *startupTiming) recordPluginConnect(name string, elapsed time.Duration, err error) {
	if t == nil || name == "" {
		return
	}
	ms := elapsed.Milliseconds()
	if ms < 0 {
		ms = 0
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.pluginItems == nil {
		t.pluginItems = map[string]traceTimelineItem{}
	}
	t.pluginItems[name] = traceTimelineItem{
		Name:   name,
		MS:     ms,
		Status: classifyTimelineStatus(err),
		Error:  trimPluginErrorPrefix(name, err),
	}
}

func (t *startupTiming) timelineSnapshot() *traceTimelineView {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.segments) == 0 {
		return nil
	}
	segments := append([]traceTimelineSegment(nil), t.segments...)
	var sumMS int64
	for _, seg := range segments {
		sumMS += seg.MS
	}
	var wallMS int64
	if !t.finishedAt.IsZero() {
		wallMS = t.finishedAt.Sub(t.origin).Milliseconds()
	} else {
		wallMS = time.Since(t.origin).Milliseconds()
	}
	totalMS := sumMS
	if wallMS > totalMS {
		totalMS = wallMS
	}
	var children map[string][]traceTimelineItem
	if len(t.pluginItems) > 0 {
		names := make([]string, 0, len(t.pluginItems))
		for name := range t.pluginItems {
			names = append(names, name)
		}
		sort.Strings(names)
		items := make([]traceTimelineItem, 0, len(names))
		for _, name := range names {
			items = append(items, t.pluginItems[name])
		}
		children = map[string][]traceTimelineItem{"plugin_connect": items}
	}
	return &traceTimelineView{
		Task:     "task_start",
		Outcome:  t.outcome,
		TotalMS:  totalMS,
		Segments: segments,
		Children: children,
	}
}

// stage records a host stage. The name is a fixed identifier; no free text
// reaches the table, so the record stays machine-readable.
func (t *startupTiming) stage(name string) {
	if t == nil {
		return
	}
	now := time.Now()
	t.mu.Lock()
	defer t.mu.Unlock()
	t.measured = append(t.measured, startupStage{
		Name:    name,
		Domain:  startupDomainHost,
		DeltaMS: now.Sub(t.lastHost).Milliseconds(),
		TotalMS: now.Sub(t.origin).Milliseconds(),
	})
	t.lastHost = now
}

// guestStage records a stage the guest reported. The guest measures itself
// and sends its own deltas; the host keeps them apart from its own.
func (t *startupTiming) guestStage(stage startupStage) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	stage.Domain = startupDomainGuest
	t.measured = append(t.measured, stage)
}

// stages returns a copy of the measured stages, in the order they happened.
func (t *startupTiming) stages() []startupStage {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]startupStage(nil), t.measured...)
}

// describe renders the stages as the key=value evidence the diagnostics
// record uses. Each stage keeps its own domain, so a reader cannot add a
// guest delta to a host delta by accident.
func (t *startupTiming) describe() string {
	stages := t.stages()
	parts := make([]string, 0, len(stages))
	for _, stage := range stages {
		parts = append(parts, fmt.Sprintf("%s.%s_delta_ms=%d %s.%s_total_ms=%d",
			stage.Domain, stage.Name, stage.DeltaMS, stage.Domain, stage.Name, stage.TotalMS))
	}
	return strings.Join(parts, " ")
}

// record writes the measurement to the diagnostics log, once per start.
func (t *startupTiming) record(profile, kind string) {
	if t == nil {
		return
	}
	stages := t.stages()
	if len(stages) == 0 {
		return
	}
	message := fmt.Sprintf("startup_timing=%s stages=%d %s", kind, len(stages), t.describe())
	_ = diagnostics.New(profile).Record("info", "startup-timing", message)
}

// startupStageMarker is the prefix the guest uses to report a stage. The
// host reads it from the setup and start output.
const startupStageMarker = "CAGE_STAGE "

// parseStartupStage reads one guest stage line. The guest sends the name and
// two numbers, all fixed fields:
//
//	CAGE_STAGE <name> delta_ms=<n> total_ms=<n>
//
// A line that does not have that shape is ignored rather than guessed at.
func parseStartupStage(line string) (startupStage, bool) {
	line = strings.TrimSpace(line)
	if !strings.HasPrefix(line, startupStageMarker) {
		return startupStage{}, false
	}
	fields := strings.Fields(strings.TrimPrefix(line, startupStageMarker))
	if len(fields) != 3 {
		return startupStage{}, false
	}
	name := fields[0]
	if !stageNameOK(name) {
		return startupStage{}, false
	}
	values := map[string]int64{}
	for _, field := range fields[1:] {
		key, value, ok := strings.Cut(field, "=")
		if !ok {
			return startupStage{}, false
		}
		number, ok := parseStageNumber(value)
		if !ok {
			return startupStage{}, false
		}
		values[key] = number
	}
	delta, hasDelta := values["delta_ms"]
	total, hasTotal := values["total_ms"]
	if !hasDelta || !hasTotal || delta < 0 || total < 0 {
		return startupStage{}, false
	}
	return startupStage{Name: name, Domain: startupDomainGuest, DeltaMS: delta, TotalMS: total}, true
}

// stageNameOK accepts the fixed identifiers the guest scripts use: lowercase
// letters, digits and underscores. Anything else is not one of ours.
func stageNameOK(name string) bool {
	if name == "" {
		return false
	}
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '_':
		default:
			return false
		}
	}
	return true
}

// parseStageNumber reads a non-negative integer, without the sign and
// overflow a strconv call would have to reject.
func parseStageNumber(value string) (int64, bool) {
	if value == "" || len(value) > 18 {
		return 0, false
	}
	var number int64
	for _, r := range value {
		if r < '0' || r > '9' {
			return 0, false
		}
		number = number*10 + int64(r-'0')
	}
	return number, true
}

// guestStageWriter collects the guest's stage lines from the output of a
// script the host streamed. The lines are picked out of the output, so a
// stage is recorded whether it arrives on standard output or on standard
// error.
type guestStageWriter struct {
	timing *startupTiming
	buffer []byte
}

// Write scans the output for stage lines and passes everything through.
func (w *guestStageWriter) Write(data []byte) (int, error) {
	w.buffer = append(w.buffer, data...)
	// A stage line is complete at its newline. Whatever is left over is a
	// partial line and waits for the next write.
	for {
		index := strings.IndexByte(string(w.buffer), '\n')
		if index < 0 {
			break
		}
		line := string(w.buffer[:index])
		w.buffer = w.buffer[index+1:]
		if stage, ok := parseStartupStage(line); ok {
			w.timing.guestStage(stage)
		}
	}
	return len(data), nil
}

// Close reads the last line, which had no newline.
func (w *guestStageWriter) Close() error {
	if len(w.buffer) == 0 {
		return nil
	}
	if stage, ok := parseStartupStage(string(w.buffer)); ok {
		w.timing.guestStage(stage)
	}
	w.buffer = nil
	return nil
}

// guestStages reads the stages the guest wrote to its stage file. The file
// holds the stages of the guest's most recent run. Lines that are not stage
// lines are ignored.
func guestStages(data []byte) []startupStage {
	var stages []startupStage
	for _, line := range strings.Split(string(data), "\n") {
		if stage, ok := parseStartupStage(line); ok {
			stages = append(stages, stage)
		}
	}
	return stages
}

// beginStartup replaces the current measurement with a new one and returns
// it. Only the most recent start is kept: a table that mixes two attempts
// cannot be read.
func (s *Server) beginStartup() *startupTiming {
	timing := startStartupTiming()
	s.startupTimingMu.Lock()
	s.startupTiming = timing
	s.startupTimingMu.Unlock()
	return timing
}

// currentStartup returns the measurement of the most recent start.
func (s *Server) currentStartup() *startupTiming {
	s.startupTimingMu.Lock()
	defer s.startupTimingMu.Unlock()
	return s.startupTiming
}

func (s *Server) traceTimelineSnapshot() *traceTimelineView {
	return s.currentStartup().timelineSnapshot()
}

// guestStageFile is where the guest writes the stages of a step whose
// output the host did not stream. The guest's own home holds it, so it
// survives the step that wrote it. The name carries no product
// identifier: the guest's files must not name the product.
const guestStageFile = ".cache/guest-stage-%s.log"

// readGuestStages asks the guest for the stages of a step. A guest that
// does not have them, or cannot be reached, contributes nothing: the host
// stages are still valid on their own.
func (s *Server) readGuestStages(ctx context.Context, step string) []startupStage {
	if step == "" {
		return nil
	}
	script := fmt.Sprintf("cat %s 2>/dev/null || true", shellescape.Quote(fmt.Sprintf(guestStageFile, step)))
	data, err := s.guest(ctx, script)
	if err != nil {
		return nil
	}
	return guestStages(data)
}
