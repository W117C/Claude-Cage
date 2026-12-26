package cage

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/Lee-xeo/Claude-Cage/internal/storagepath"
	"github.com/Lee-xeo/Claude-Cage/internal/vmname"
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

func TestLookupMatchesSeparateFunctions(t *testing.T) {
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
		setup func(t *testing.T, profile string) []string
	}{
		{"no record", func(t *testing.T, profile string) []string {
			return []string{filepath.Clean(profile) + "-workspace", DefaultEnvironmentDir(profile)}
		}},
		{"record with directory only", func(t *testing.T, profile string) []string {
			env := filepath.Join(profile, "env")
			writeRecord(t, profile, env, "")
			return []string{env, filepath.Join(profile, "other")}
		}},
		{"record with identity", func(t *testing.T, profile string) []string {
			env := filepath.Join(profile, "env")
			id := filepath.Join(profile, "identity")
			writeRecord(t, profile, env, id)
			return []string{env, id}
		}},
		{"record with empty directory", func(t *testing.T, profile string) []string {
			writeRecord(t, profile, "", "")
			return []string{filepath.Clean(profile) + "-workspace"}
		}},
		{"record with relative directory is rejected", func(t *testing.T, profile string) []string {
			writeRecord(t, profile, "relative/env", "")
			return []string{filepath.Clean(profile) + "-workspace"}
		}},
		{"legacy workspace with an existing VM", func(t *testing.T, profile string) []string {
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
			return []string{legacy, filepath.Clean(profile) + "-workspace"}
		}},
		{"custom environment-storage.json", func(t *testing.T, profile string) []string {
			ext := t.TempDir()
			rec := storagepath.Record{Directory: ext, ID: "0123456789abcdef0123456789abcdef"}
			data, err := json.Marshal(rec)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(profile, storagepath.LocationFile), data, 0600); err != nil {
				t.Fatal(err)
			}
			return []string{filepath.Clean(profile) + "-workspace", DefaultEnvironmentDir(profile)}
		}},
		{"symlinked state directory", func(t *testing.T, profile string) []string {
			realState := t.TempDir()
			if err := os.Symlink(realState, filepath.Join(profile, "state")); err != nil {
				t.Skip("symlink unavailable: " + err.Error())
			}
			ws := filepath.Join(profile, "ws")
			vmDir := filepath.Join(realState, "lima", InstanceName(profile, ws))
			if err := os.MkdirAll(vmDir, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(vmDir, "lima.yaml"), []byte("{}"), 0600); err != nil {
				t.Fatal(err)
			}
			return []string{ws, filepath.Clean(profile) + "-workspace"}
		}},
		{"legacy -workspace directory", func(t *testing.T, profile string) []string {
			prev := filepath.Clean(profile) + "-workspace"
			vmDir := filepath.Join(profile, "state", "lima", InstanceName(profile, prev))
			if err := os.MkdirAll(vmDir, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(vmDir, "lima.yaml"), []byte("{}"), 0600); err != nil {
				t.Fatal(err)
			}
			return []string{prev}
		}},
		{"truncated socket-limit instance directory", func(t *testing.T, profile string) []string {
			ws := filepath.Join(profile, "ws-truncated")
			home := filepath.Join(profile, "state", "lima")
			full := vmname.HomeLimit(home, false).Name(ws)
			truncated := vmname.Limit(len(full) - 2).Name(ws)
			if truncated == full {
				// Pick a smaller limit guaranteed to truncate while preserving the hash suffix.
				truncated = vmname.Limit(14).Name(ws)
			}
			vmDir := filepath.Join(home, truncated)
			if err := os.MkdirAll(vmDir, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(vmDir, "lima.yaml"), []byte("{}"), 0600); err != nil {
				t.Fatal(err)
			}
			return []string{ws, filepath.Clean(profile) + "-workspace"}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			profile := t.TempDir()
			workspaces := tc.setup(t, profile)
			wantDir := EnvironmentDir(profile)
			wantPathDir, wantPathID := EnvironmentPaths(profile)
			wantIdentity := EnvironmentIdentityDir(profile)
			if wantPathID != wantIdentity {
				t.Fatalf("sanity: EnvironmentPaths identity %q != EnvironmentIdentityDir %q", wantPathID, wantIdentity)
			}
			lookup := NewLookup(profile)
			if got := lookup.EnvironmentDir(); got != wantDir {
				t.Fatalf("Lookup.EnvironmentDir() = %q, want %q", got, wantDir)
			}
			gotDir, gotID := lookup.EnvironmentPaths()
			if gotDir != wantPathDir || gotID != wantPathID {
				t.Fatalf("Lookup.EnvironmentPaths() = (%q, %q), want (%q, %q)", gotDir, gotID, wantPathDir, wantPathID)
			}
			for _, ws := range workspaces {
				wantName := InstanceName(profile, ws)
				if gotName := lookup.InstanceName(ws); gotName != wantName {
					t.Fatalf("Lookup.InstanceName(%q) = %q, want %q", ws, gotName, wantName)
				}
			}
		})
	}
}
