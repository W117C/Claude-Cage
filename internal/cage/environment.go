package cage

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/Lee-xeo/Claude-Cage/internal/fscount"
	"github.com/Lee-xeo/Claude-Cage/internal/paths"
	"github.com/Lee-xeo/Claude-Cage/internal/storagepath"
	"github.com/Lee-xeo/Claude-Cage/internal/vmname"
)

type EnvironmentRecord struct {
	Directory         string `json:"directory"`
	IdentityDirectory string `json:"identity_directory,omitempty"`
}

func LoadEnvironmentRecord(profile string) (EnvironmentRecord, error) {
	var saved EnvironmentRecord
	data, err := fscount.ReadFile(filepath.Join(profile, "environment.json"))
	if errors.Is(err, os.ErrNotExist) {
		return saved, nil
	}
	if err != nil {
		return saved, err
	}
	if json.Unmarshal(data, &saved) != nil || !filepath.IsAbs(saved.Directory) ||
		saved.IdentityDirectory != "" && !filepath.IsAbs(saved.IdentityDirectory) {
		return saved, errors.New("环境工作目录记录无效，请保留原配置并导出诊断记录")
	}
	return saved, nil
}

// Lookup memoizes profile record reads and physical path resolutions within a
// single request (such as one /api/status poll). It is not safe for concurrent
// use and must never be shared across requests.
type Lookup struct {
	profile       string
	memo          *paths.Memo
	recordLoaded  bool
	record        EnvironmentRecord
	recordErr     error
	homeLoaded    bool
	home          string
	homeLogical   bool
	entriesLoaded bool
	entries       []os.DirEntry
}

// NewLookup returns a request-scoped lookup cache for profile.
func NewLookup(profile string) *Lookup {
	return &Lookup{profile: profile, memo: paths.NewMemo()}
}

func (l *Lookup) loadRecord() (EnvironmentRecord, error) {
	if l == nil {
		return LoadEnvironmentRecord("")
	}
	if !l.recordLoaded {
		l.record, l.recordErr = LoadEnvironmentRecord(l.profile)
		l.recordLoaded = true
	}
	return l.record, l.recordErr
}

func (l *Lookup) limaHome() (string, bool) {
	if !l.homeLoaded {
		home := filepath.Join(l.profile, "state", "lima")
		_, err := l.memo.Stat(filepath.Join(l.profile, storagepath.LocationFile))
		logical := err == nil
		if effective, e := profileLimaHomeWith(l.profile, logical, l.memo); e == nil {
			home = effective
			logical = true // The effective home is already resolved as needed.
		}
		l.home = home
		l.homeLogical = logical
		l.homeLoaded = true
	}
	return l.home, l.homeLogical
}

func (l *Lookup) homeEntries(home string) []os.DirEntry {
	if !l.entriesLoaded {
		l.entries, _ = fscount.ReadDir(home)
		l.entriesLoaded = true
	}
	return l.entries
}

func (l *Lookup) defaultEnvironmentDir() string {
	fscount.CountDefaultEnvironmentDir()
	return storagepath.TransfersWith(l.profile, l.memo)
}

func (l *Lookup) legacyEnvironmentDir() string {
	var legacy struct {
		Workspace string `json:"workspace"`
	}
	if b, err := fscount.ReadFile(filepath.Join(l.profile, "workbench.json")); err == nil && json.Unmarshal(b, &legacy) == nil && filepath.IsAbs(legacy.Workspace) {
		if _, err := l.memo.Stat(filepath.Join(l.profile, "state", "lima", l.InstanceName(legacy.Workspace), "lima.yaml")); err == nil {
			return legacy.Workspace
		}
	}
	previous := filepath.Clean(l.profile) + "-workspace"
	if _, err := l.memo.Stat(filepath.Join(l.profile, "state", "lima", l.InstanceName(previous), "lima.yaml")); err == nil {
		return previous
	}
	return l.defaultEnvironmentDir()
}

// EnvironmentDir matches EnvironmentDir(profile), reusing lookups made in l.
func (l *Lookup) EnvironmentDir() string {
	if saved, err := l.loadRecord(); err == nil && saved.Directory != "" {
		return saved.Directory
	}
	return l.legacyEnvironmentDir()
}

// EnvironmentPaths matches EnvironmentPaths(profile), reusing lookups made in l.
func (l *Lookup) EnvironmentPaths() (directory, identity string) {
	saved, err := l.loadRecord()
	record := err == nil
	if record && saved.Directory != "" {
		directory = saved.Directory
	} else {
		directory = l.legacyEnvironmentDir()
	}
	identity = directory
	if record && saved.IdentityDirectory != "" {
		identity = saved.IdentityDirectory
	}
	return directory, identity
}

// InstanceName matches InstanceName(profile, workspace), reusing lookups made in l.
func (l *Lookup) InstanceName(workspace string) string {
	if saved, err := l.loadRecord(); err == nil && saved.IdentityDirectory != "" &&
		paths.Equal(paths.Host(filepath.Clean(workspace)), paths.Host(filepath.Clean(saved.Directory))) {
		workspace = saved.IdentityDirectory
	}
	home, logical := l.limaHome()
	dir := paths.Host(filepath.Clean(workspace))
	expected := vmname.HomeLimit(home, logical).Name(dir)
	if _, err := l.memo.Stat(filepath.Join(home, expected)); err == nil {
		return expected
	}
	entries := l.homeEntries(home)
	var old string
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() || !strings.HasSuffix(name, expected[len(expected)-9:]) || vmname.Limit(len(name)).Name(dir) != name {
			continue
		}
		if _, err := l.memo.Stat(filepath.Join(home, name, "lima.yaml")); err != nil {
			continue
		}
		if old != "" {
			return expected
		}
		old = name
	}
	if old != "" {
		return old
	}
	return expected
}

// DefaultEnvironmentDir keeps download transfers outside the default profile,
// including independent profiles stored below that profile's directory.
func DefaultEnvironmentDir(profile string) string {
	fscount.CountDefaultEnvironmentDir()
	return storagepath.Transfers(profile)
}

// EnvironmentDir is the internal transfer directory, independent of the selected
// project. Existing records and VM names retain their legacy paths.
func EnvironmentDir(profile string) string {
	if saved, err := LoadEnvironmentRecord(profile); err == nil && saved.Directory != "" {
		return saved.Directory
	}
	return legacyEnvironmentDir(profile)
}

// EnvironmentPaths resolves the transfer directory and the identity directory
// from a single record read. A window that polls status needs both, and
// resolving them separately walks the profile twice.
func EnvironmentPaths(profile string) (directory, identity string) {
	saved, err := LoadEnvironmentRecord(profile)
	record := err == nil
	if record && saved.Directory != "" {
		directory = saved.Directory
	} else {
		directory = legacyEnvironmentDir(profile)
	}
	identity = directory
	if record && saved.IdentityDirectory != "" {
		identity = saved.IdentityDirectory
	}
	return directory, identity
}

// legacyEnvironmentDir keeps upgrades pointing at the virtual disk they
// already have, before the record was written.
func legacyEnvironmentDir(profile string) string {
	// CLI and desktop upgrades must retain the same existing virtual disk.
	var legacy struct {
		Workspace string `json:"workspace"`
	}
	if b, err := fscount.ReadFile(filepath.Join(profile, "workbench.json")); err == nil && json.Unmarshal(b, &legacy) == nil && filepath.IsAbs(legacy.Workspace) {
		if _, err := fscount.Stat(filepath.Join(profile, "state", "lima", InstanceName(profile, legacy.Workspace), "lima.yaml")); err == nil {
			return legacy.Workspace
		}
	}
	previous := filepath.Clean(profile) + "-workspace"
	if _, err := fscount.Stat(filepath.Join(profile, "state", "lima", InstanceName(profile, previous), "lima.yaml")); err == nil {
		return previous
	}
	return DefaultEnvironmentDir(profile)
}

func EnvironmentIdentityDir(profile string) string {
	if saved, err := LoadEnvironmentRecord(profile); err == nil && saved.IdentityDirectory != "" {
		return saved.IdentityDirectory
	}
	return EnvironmentDir(profile)
}

// InstanceName is shared by the controller and each Cage CLI subprocess.
// It uses the same spelling as the CLI's AbsDir, including Windows drives.
func InstanceName(profile, workspace string) string {
	if saved, err := LoadEnvironmentRecord(profile); err == nil && saved.IdentityDirectory != "" &&
		paths.Equal(paths.Host(filepath.Clean(workspace)), paths.Host(filepath.Clean(saved.Directory))) {
		workspace = saved.IdentityDirectory
	}
	home := filepath.Join(profile, "state", "lima")
	_, err := fscount.Stat(filepath.Join(profile, storagepath.LocationFile))
	logical := err == nil
	if effective, e := ProfileLimaHome(profile, logical); e == nil {
		home = effective
		logical = true // The effective home is already resolved as needed.
	}
	dir := paths.Host(filepath.Clean(workspace))
	expected := vmname.HomeLimit(home, logical).Name(dir)
	if _, err := fscount.Stat(filepath.Join(home, expected)); err == nil {
		return expected
	}
	// A profile restored from a different path can contain an instance made
	// under a previous socket limit. Only accept a unique, valid truncation
	// of this exact workspace's name, confirmed by a persistent Lima config.
	entries, _ := fscount.ReadDir(home)
	var old string
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() || !strings.HasSuffix(name, expected[len(expected)-9:]) || vmname.Limit(len(name)).Name(dir) != name {
			continue
		}
		if _, err := fscount.Stat(filepath.Join(home, name, "lima.yaml")); err != nil {
			continue
		}
		if old != "" {
			return expected
		}
		old = name
	}
	if old != "" {
		return old
	}
	return expected
}
