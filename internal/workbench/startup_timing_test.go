package workbench

import (
	"strings"
	"testing"
	"time"
)

func TestParseStartupStageAcceptsOnlyTheFixedShape(t *testing.T) {
	stage, ok := parseStartupStage("CAGE_STAGE apt_packages delta_ms=1234 total_ms=5678")
	if !ok {
		t.Fatal("a well-formed stage line was rejected")
	}
	if stage.Name != "apt_packages" || stage.DeltaMS != 1234 || stage.TotalMS != 5678 {
		t.Fatalf("unexpected stage: %+v", stage)
	}
	if stage.Domain != startupDomainGuest {
		t.Fatalf("a guest stage was recorded in the %s domain", stage.Domain)
	}
	for _, line := range []string{
		"",
		"apt_packages delta_ms=1 total_ms=2",
		"CAGE_STAGE",
		"CAGE_STAGE apt_packages delta_ms=1",
		"CAGE_STAGE apt_packages delta_ms=1 total_ms=2 extra=3",
		"CAGE_STAGE apt_packages delta_ms=1 total_ms",
		"CAGE_STAGE apt_packages delta_ms=-1 total_ms=2",
		"CAGE_STAGE apt_packages delta_ms=1.5 total_ms=2",
		"CAGE_STAGE Apt-Packages delta_ms=1 total_ms=2",
		"CAGE_STAGE apt/packages delta_ms=1 total_ms=2",
	} {
		if _, ok := parseStartupStage(line); ok {
			t.Fatalf("a malformed stage line was accepted: %q", line)
		}
	}
}

func TestGuestStagesAreKeptApartFromHostStages(t *testing.T) {
	timing := startStartupTiming()
	timing.stage("proxy_prepare")
	for _, stage := range guestStages([]byte("CAGE_STAGE boot_services delta_ms=10 total_ms=20\nnoise\nCAGE_STAGE wait_services delta_ms=30 total_ms=50\n")) {
		timing.guestStage(stage)
	}
	timing.stage("attach")
	described := timing.describe()
	// The two domains carry their own names, so nobody can add a guest
	// delta to a host delta by accident.
	for _, want := range []string{
		"host.proxy_prepare_delta_ms=",
		"host.proxy_prepare_total_ms=",
		"guest.boot_services_delta_ms=10",
		"guest.boot_services_total_ms=20",
		"guest.wait_services_delta_ms=30",
		"guest.wait_services_total_ms=50",
		"host.attach_delta_ms=",
	} {
		if !strings.Contains(described, want) {
			t.Fatalf("missing %q in %q", want, described)
		}
	}
	if strings.Contains(described, "host.boot_services") {
		t.Fatalf("a guest stage was attributed to the host: %q", described)
	}
}

func TestHostStagesCarryTheirOwnDeltaAndTotal(t *testing.T) {
	timing := startStartupTiming()
	timing.stage("first")
	time.Sleep(2 * time.Millisecond)
	timing.stage("second")
	stages := timing.stages()
	if len(stages) != 2 {
		t.Fatalf("expected two host stages, got %d", len(stages))
	}
	for _, stage := range stages {
		if stage.Domain != startupDomainHost {
			t.Fatalf("host stage in the %s domain: %+v", stage.Domain, stage)
		}
	}
	// The second stage's total is larger than its own delta: the host clock
	// is one clock, so the totals grow.
	if stages[1].TotalMS < stages[1].DeltaMS {
		t.Fatalf("the total is smaller than the delta: %+v", stages[1])
	}
	if stages[0].DeltaMS > stages[1].DeltaMS {
		t.Fatalf("the deltas are not in order: %+v", stages)
	}
}

func TestGuestStageWriterPicksStagesOutOfTheOutput(t *testing.T) {
	timing := startStartupTiming()
	writer := &guestStageWriter{timing: timing}
	// The stage line arrives split across two writes, as a pipe can deliver
	// it. It is recorded once the line is complete.
	if _, err := writer.Write([]byte("some output\nCAGE_STAGE boot_services del")); err != nil {
		t.Fatal(err)
	}
	if len(timing.stages()) != 0 {
		t.Fatal("a partial line was recorded as a stage")
	}
	if _, err := writer.Write([]byte("ta_ms=10 total_ms=20\nmore output\n")); err != nil {
		t.Fatal(err)
	}
	stages := timing.stages()
	if len(stages) != 1 {
		t.Fatalf("expected one stage, got %d", len(stages))
	}
	if stages[0].Name != "boot_services" || stages[0].DeltaMS != 10 || stages[0].TotalMS != 20 {
		t.Fatalf("unexpected stage: %+v", stages[0])
	}
	// The last line, which had no newline, is read when the stream ends.
	if _, err := writer.Write([]byte("CAGE_STAGE wait_services delta_ms=5 total_ms=9")); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	stages = timing.stages()
	if len(stages) != 2 || stages[1].Name != "wait_services" {
		t.Fatalf("the final stage was lost: %+v", stages)
	}
}

func TestGuestStageWriterRecordsNothingForOrdinaryOutput(t *testing.T) {
	timing := startStartupTiming()
	writer := &guestStageWriter{timing: timing}
	for _, line := range []string{
		"APT_FAILED exit=100 command=apt-get update\n",
		"CAGE_STAGE bad name delta_ms=1 total_ms=2\n",
		"CAGE_TOOL_BYTES 100 200\n",
		"\n",
	} {
		if _, err := writer.Write([]byte(line)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if stages := timing.stages(); len(stages) != 0 {
		t.Fatalf("ordinary output was read as stages: %+v", stages)
	}
}

func TestGuestStageFileLinesAreRead(t *testing.T) {
	// The file the guest writes has the same shape as the lines it prints.
	stages := guestStages([]byte("CAGE_STAGE boot_services delta_ms=10 total_ms=20\nCAGE_STAGE wait_services delta_ms=30 total_ms=50\n"))
	if len(stages) != 2 {
		t.Fatalf("expected two stages, got %d", len(stages))
	}
	if stages[0].Name != "boot_services" || stages[1].TotalMS != 50 {
		t.Fatalf("unexpected stages: %+v", stages)
	}
}
