package store

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
)

// testDirs returns relup's folders in a new temporary home, and a lock.
func testDirs(t *testing.T) (Dirs, *Lock) {
	t.Helper()
	d, err := XDGDirs(func(string) string { return "" }, t.TempDir(), "relup")
	if err != nil {
		t.Fatal(err)
	}
	l, err := AcquireLock(t.Context(), d.LockFile(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Release() })
	return d, l
}

func addProgram(name string) func(*Config) error {
	return func(c *Config) error {
		c.Programs = append(c.Programs, Program{Name: name, RepoID: int64(len(c.Programs) + 1)})
		return nil
	}
}

func writeRaw(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readRaw(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestConfigMissing(t *testing.T) {
	d, _ := testDirs(t)
	c, status, err := LoadConfig(d)
	if status != Missing || err != nil || len(c.Programs) != 0 {
		t.Errorf("LoadConfig() with no file = %+v, %v, %v; want empty, Missing, nil", c, status, err)
	}
}

func TestUpdateConfig(t *testing.T) {
	d, l := testDirs(t)
	if err := l.UpdateConfig(d, addProgram("localsend")); err != nil {
		t.Fatalf("UpdateConfig() returned error %v", err)
	}
	first := readRaw(t, d.ConfigFile())
	if err := l.UpdateConfig(d, addProgram("zen")); err != nil {
		t.Fatalf("UpdateConfig() returned error %v", err)
	}
	c, status, err := LoadConfig(d)
	if status != Loaded || err != nil {
		t.Fatalf("LoadConfig() = %v, %v; want Loaded", status, err)
	}
	want := Config{Format: ConfigFormat, Programs: []Program{{Name: "localsend", RepoID: 1}, {Name: "zen", RepoID: 2}}}
	if diff := cmp.Diff(want, c, cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("LoadConfig() differs (-want +got):\n%s", diff)
	}
	if got := readRaw(t, d.ConfigFile()+".bak"); got != first {
		t.Errorf("the previous good copy = %q, want the first save %q", got, first)
	}
	if got, want := mode(t, d.ConfigFile()), os.FileMode(0o600); got != want {
		t.Errorf("config.json has mode %v, want %v", got, want)
	}
	if got, want := mode(t, d.Config), os.FileMode(0o700); got != want {
		t.Errorf("relup's config folder has mode %v, want %v", got, want)
	}
}

// TestFormats pins the fields each format number stands for: a change
// to the fields here needs a new number, so that an older build opens the
// file read-only instead of dropping fields it doesn't know. The number
// alone doesn't make this build read an older file's removed fields: that
// takes a conversion.
func TestFormats(t *testing.T) {
	for _, tt := range []struct {
		name  string
		value any
		want  string
	}{
		{"config.json", Config{Format: ConfigFormat, Programs: []Program{{}}, Watched: []Watched{{}}},
			`{"format":3,"programs":[{"name":"","repo_id":0,"owner":"","repo":"","command":"","product":"","prefixes":[],"prereleases":false,` +
				`"single_file":false,"file_pattern":"","inside":"","inside_path":"","menu":"","report_only":false,"keep_installing":false,"pinned":"","skipped":[]}],"watched":[{"repo_id":0,"owner":"","repo":"","prereleases":false}]}`},
		{"state.json", State{Format: StateFormat, Programs: []ProgramState{{}}, Watched: []WatchedState{{}}},
			`{"format":3,"programs":[{"name":"","repo_id":0,"product":"","version":"","released":"0001-01-01T00:00:00Z","installed":"0001-01-01T00:00:00Z",` +
				`"sha256":"","no_digest":false,"file":"","program_sha256":"","package":"","package_version":"","command":"","folder":{"path":"","program":"","files":[]},"old":[],"menu":{"path":"","icon":""}}],"watched":[{"repo_id":0,"checked":"0001-01-01T00:00:00Z","latest":"0001-01-01T00:00:00Z","seen":"0001-01-01T00:00:00Z"}]}`},
	} {
		got, err := json.Marshal(tt.value)
		if err != nil || string(got) != tt.want {
			t.Errorf("%s = %s, %v; want %s", tt.name, got, err, tt.want)
		}
	}
}

func TestUpdateConfigChangeFails(t *testing.T) {
	d, l := testDirs(t)
	if err := l.UpdateConfig(d, addProgram("localsend")); err != nil {
		t.Fatal(err)
	}
	before := readRaw(t, d.ConfigFile())
	refused := errors.New("refused")
	if err := l.UpdateConfig(d, func(*Config) error { return refused }); !errors.Is(err, refused) {
		t.Errorf("UpdateConfig() with a failing change = %v, want %v", err, refused)
	}
	if got := readRaw(t, d.ConfigFile()); got != before {
		t.Errorf("after a failed change config.json = %q, want it unchanged", got)
	}
}

// TestUpdateConfigInterleaved runs two changing runs at once, each adding
// programs under the lock: nothing from either is lost.
func TestUpdateConfigInterleaved(t *testing.T) {
	d, l := testDirs(t)
	_ = l.Release() // the runs take it themselves
	var wg sync.WaitGroup
	for run := range 2 {
		wg.Go(func() {
			for i := range 20 {
				lock, err := AcquireLock(t.Context(), d.LockFile(), nil)
				if err != nil {
					t.Error(err)
					return
				}
				if err := lock.UpdateConfig(d, addProgram(fmt.Sprintf("run%d-%d", run, i))); err != nil {
					t.Error(err)
				}
				_ = lock.Release()
			}
		})
	}
	wg.Wait()
	c, _, err := LoadConfig(d)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Programs) != 40 {
		t.Errorf("after two runs of 20 changes config.json has %d programs, want 40", len(c.Programs))
	}
}

func TestConfigDamaged(t *testing.T) {
	tests := []struct {
		name, data string
	}{
		{"not JSON", "{ not json"},
		{"empty", ""},
		{"no format", `{"programs": []}`},
		{"format zero", `{"format": 0, "programs": []}`},
		{"an unknown field", `{"format": 1, "programs": [], "colour": "red"}`},
		{"an unknown field in a program", `{"format": 1, "programs": [{"name": "zen", "extra": 1}]}`},
		{"a duplicate field", `{"format": 1, "format": 1, "programs": []}`},
		{"a wrong type", `{"format": 1, "programs": "zen"}`},
		{"invalid UTF-8", "{\"format\": 1, \"programs\": [{\"name\": \"\xff\"}]}"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d, l := testDirs(t)
			writeRaw(t, d.ConfigFile(), tt.data)
			c, status, err := LoadConfig(d)
			var damaged *DamagedError
			if status != Damaged || !errors.As(err, &damaged) || len(c.Programs) != 0 {
				t.Errorf("LoadConfig() = %+v, %v, %v; want empty, Damaged, a DamagedError", c, status, err)
			}
			if err := l.UpdateConfig(d, addProgram("x")); !errors.As(err, &damaged) {
				t.Errorf("UpdateConfig() on a damaged file = %v, want a DamagedError", err)
			}
			if got := readRaw(t, d.ConfigFile()); got != tt.data {
				t.Errorf("UpdateConfig() changed a damaged file to %q", got)
			}
		})
	}
}

// TestConfigNewer checks a file from a newer build: read for read-only
// commands, never changed.
func TestConfigNewer(t *testing.T) {
	d, l := testDirs(t)
	data := fmt.Sprintf(`{"format": %d, "programs": [{"name": "zen", "repo_id": 7, "new_choice": true}], "settings": {}}`, ConfigFormat+1)
	writeRaw(t, d.ConfigFile(), data)
	c, status, err := LoadConfig(d)
	var newer *NewerError
	if status != Newer || !errors.As(err, &newer) || newer.Found != ConfigFormat+1 || len(c.Programs) != 1 || c.Programs[0].Name != "zen" {
		t.Errorf("LoadConfig() of a newer format = %+v, %v, %v; want zen, Newer, a NewerError", c, status, err)
	}
	err = l.UpdateConfig(d, addProgram("x"))
	if !errors.As(err, &newer) || newer.Found != ConfigFormat+1 || newer.Known != ConfigFormat {
		t.Fatalf("UpdateConfig() on a newer format = %v, want a NewerError", err)
	}
	if want := fmt.Sprintf("(format %d; this build knows %d)", ConfigFormat+1, ConfigFormat); !strings.Contains(err.Error(), want) {
		t.Errorf("the error %q doesn't say %q", err, want)
	}
	if got := readRaw(t, d.ConfigFile()); got != data {
		t.Errorf("UpdateConfig() changed a newer file to %q", got)
	}
}

// testDoc is a file in format 2, for upgrading a format 1 file.
type testDoc struct {
	Format int    `json:"format"`
	Old    string `json:"old"`
	New    string `json:"new"`
}

func TestUpdateUpgradesOlderFormat(t *testing.T) {
	path := filepath.Join(t.TempDir(), "doc.json")
	writeRaw(t, path, `{"format": 1, "old": "kept"}`)
	err := update(path, 2, func(v *testDoc) error {
		v.Format, v.New = 2, "added"
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	got, status, found, err := load[testDoc](path, 2)
	if want := (testDoc{2, "kept", "added"}); got != want || status != Loaded || found != 2 || err != nil {
		t.Errorf("after upgrading: %+v, %v, format %d, %v; want %+v, Loaded, 2", got, status, found, err, want)
	}
}

func TestRestoreConfig(t *testing.T) {
	d, l := testDirs(t)
	if HasPreviousConfig(d) {
		t.Error("HasPreviousConfig() with no files = true")
	}
	if err := l.RestoreConfig(d); err == nil {
		t.Error("RestoreConfig() with no previous copy succeeded")
	}
	for _, name := range []string{"localsend", "zen"} {
		if err := l.UpdateConfig(d, addProgram(name)); err != nil {
			t.Fatal(err)
		}
	}
	writeRaw(t, d.ConfigFile(), "garbage")
	if !HasPreviousConfig(d) {
		t.Fatal("HasPreviousConfig() = false, want true")
	}
	if err := l.RestoreConfig(d); err != nil {
		t.Fatalf("RestoreConfig() returned error %v", err)
	}
	c, status, err := LoadConfig(d)
	if status != Loaded || err != nil || len(c.Programs) != 1 || c.Programs[0].Name != "localsend" {
		t.Errorf("after RestoreConfig(): %+v, %v, %v; want the first save", c, status, err)
	}
	if got := readRaw(t, d.ConfigFile()+".damaged"); got != "garbage" {
		t.Errorf("the damaged file kept as %q, want %q", got, "garbage")
	}
}

func TestResetState(t *testing.T) {
	d, l := testDirs(t)
	if err := l.UpdateState(d, func(*State) error { return nil }); err != nil {
		t.Fatal(err)
	}
	writeRaw(t, d.StateFile(), `{"format": 1, "unknown": true}`)
	if _, status, _ := LoadState(d); status != Damaged {
		t.Fatalf("LoadState() = %v, want Damaged", status)
	}
	if err := l.ResetState(d); err != nil {
		t.Fatalf("ResetState() returned error %v", err)
	}
	if _, status, err := LoadState(d); status != Missing || err != nil {
		t.Errorf("after ResetState(): %v, %v; want Missing", status, err)
	}
	if got := readRaw(t, d.StateFile()+".damaged"); got != `{"format": 1, "unknown": true}` {
		t.Errorf("the damaged file kept as %q", got)
	}
	if err := l.UpdateState(d, func(*State) error { return nil }); err != nil {
		t.Errorf("UpdateState() after a reset returned error %v", err)
	}
}

func TestLoadTooLarge(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(maxFileSize + 1); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	if _, status, _, err := load[Config](path, ConfigFormat); status != Damaged || err == nil {
		t.Errorf("load() of a file over the limit = %v, %v; want Damaged", status, err)
	}
}

// TestUpdateState checks that a program's record is saved and read back.
func TestUpdateState(t *testing.T) {
	d, l := testDirs(t)
	if err := l.UpdateState(d, func(s *State) error {
		s.Programs = append(s.Programs, ProgramState{Name: "zen"})
		return nil
	}); err != nil {
		t.Fatalf("UpdateState() returned error %v", err)
	}
	s, status, err := LoadState(d)
	if err != nil || status != Loaded {
		t.Fatalf("LoadState() = %+v, %v, %v", s, status, err)
	}
	want := State{Format: StateFormat, Programs: []ProgramState{{Name: "zen"}}}
	if diff := cmp.Diff(want, s, cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("LoadState() differs (-want +got):\n%s", diff)
	}
}

// TestCommandName checks that a program keeps its command under every name
// it's given, and that a file from before there was one reads the same.
func TestCommandName(t *testing.T) {
	d, _ := testDirs(t)
	writeRaw(t, d.ConfigFile(), `{"format": 1, "programs": [{"name": "zen", "repo_id": 7}]}`)
	c, status, err := LoadConfig(d)
	if err != nil || status != Loaded || c.Programs[0].CommandName() != "zen" {
		t.Fatalf("LoadConfig() of format 1 = %+v, %v, %v; want the command zen", c, status, err)
	}
	p := c.Programs[0]
	p.Rename("browser")
	if p.Name != "browser" || p.CommandName() != "zen" {
		t.Errorf("Rename(browser) = %+v; want the command to stay zen", p)
	}
	p.Rename("zen")
	if p.Name != "zen" || p.Command != "" {
		t.Errorf("Rename(zen) = %+v; want it as it was", p)
	}
}
