package tailnetassets

import (
	"errors"
	"io/fs"
	"runtime"
	"testing"
)

// The embedded guest program belongs to the build target, never the machine
// running the build.
func TestArchMatchesBuildTarget(t *testing.T) {
	if got := Arch(); got != runtime.GOARCH {
		t.Fatalf("Arch() = %q, want build target %q", got, runtime.GOARCH)
	}
}

func TestLinuxRefusesOtherArchitecture(t *testing.T) {
	other := "arm64"
	if runtime.GOARCH == "arm64" {
		other = "amd64"
	}
	f, err := Linux(other)
	if err == nil {
		f.Close()
		t.Fatalf("Linux(%q) succeeded on a %s build", other, runtime.GOARCH)
	}
	if !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Linux(%q) error = %v, want fs.ErrNotExist", other, err)
	}
}

// `make tailnet-assets` writes the program for the build target; a checkout
// that has not generated it still compiles and reports it missing here.
func TestLinuxPayloadOfBuildTarget(t *testing.T) {
	f, err := Linux(runtime.GOARCH)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			t.Skipf("tailnet asset for %s not generated (run make tailnet-assets)", runtime.GOARCH)
		}
		t.Fatal(err)
	}
	f.Close()
}
