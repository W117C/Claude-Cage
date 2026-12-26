package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Lee-xeo/Claude-Cage/internal/observability"
)

// TestDebugProfileFlagOpensTheSwitch checks that the command-line switch
// turns the profile listener on for this run, and that a run without it
// leaves the switch off.
func TestDebugProfileFlagOpensTheSwitch(t *testing.T) {
	config := filepath.Join(t.TempDir(), "profile", "config.json")
	t.Setenv("CLAUDE_CAGE_CONFIG", config)
	t.Setenv(observability.EnvProfile, "")
	previous := os.Args
	t.Cleanup(func() { os.Args = previous })

	// A run without the switch leaves the profile listener off.
	os.Args = []string{"cage", "version"}
	if code := run(); code != 0 {
		t.Fatalf("version returned %d", code)
	}
	if observability.Enabled() {
		t.Fatal("a run without the switch opened the profile listener")
	}

	// The switch is taken off the arguments before the router sees them, so
	// the command still runs.
	os.Args = []string{"cage", "--debug-profile", "version"}
	if code := run(); code != 0 {
		t.Fatalf("version with --debug-profile returned %d", code)
	}
	if !observability.Enabled() {
		t.Fatal("--debug-profile did not open the profile switch")
	}
}
