package cage

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// EnvironmentPaths must return exactly what resolving the two directories
// separately returns, across every shape environment.json can take. The status
// snapshot swapped one for the other, so any divergence changes /api/status.
func TestEnvironmentPathsMatchesSeparateLookups(t *testing.T) {
	writeRecord := func(t *testing.T, profile, directory, identity string) {
		t.Helper()
		rec := map[string]string{"directory": directory}
		if identity != "" {
			rec["identity_directory"] = identity
		}
		data, err := json.Marshal(rec)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(profile, "environment.json"), data, 0600); err != nil {
			t.Fatal(err)
		}
	}

	cases := []struct {
		name  string
		setup func(t *testing.T, profile string)
	}{
		{"no record", func(t *testing.T, profile string) {}},
		{"record with directory only", func(t *testing.T, profile string) {
			writeRecord(t, profile, filepath.Join(profile, "env"), "")
		}},
		{"record with identity", func(t *testing.T, profile string) {
			writeRecord(t, profile, filepath.Join(profile, "env"), filepath.Join(profile, "identity"))
		}},
		{"record with empty directory", func(t *testing.T, profile string) {
			writeRecord(t, profile, "", "")
		}},
		{"record with relative directory is rejected", func(t *testing.T, profile string) {
			writeRecord(t, profile, "relative/env", "")
		}},
		{"legacy workspace with an existing VM", func(t *testing.T, profile string) {
			legacy := filepath.Join(profile, "legacy")
			prefs, _ := json.Marshal(map[string]string{"workspace": legacy})
			if err := os.WriteFile(filepath.Join(profile, "workbench.json"), prefs, 0600); err != nil {
				t.Fatal(err)
			}
			vmDir := filepath.Join(profile, "state", "lima", InstanceName(profile, legacy))
			if err := os.MkdirAll(vmDir, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(vmDir, "lima.yaml"), []byte("{}"), 0600); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			profile := t.TempDir()
			tc.setup(t, profile)
			wantDir := EnvironmentDir(profile)
			wantIdentity := EnvironmentIdentityDir(profile)
			dir, identity := EnvironmentPaths(profile)
			if dir != wantDir || identity != wantIdentity {
				t.Fatalf("got (%q, %q), want (%q, %q)", dir, identity, wantDir, wantIdentity)
			}
		})
	}
}
