package store

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testLog(t *testing.T, d Dirs) *Log {
	t.Helper()
	now := func() time.Time { return time.Date(2026, 12, 22, 14, 56, 41, 0, time.UTC) }
	return NewLog(d, "/home/me", false, now, func(err error) { t.Error(err) })
}

func TestLogRotates(t *testing.T) {
	d := Dirs{State: filepath.Join(t.TempDir(), "relup")}
	first := testLog(t, d)
	first.Asked("first")
	info, err := os.Stat(d.LogFile())
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("the log: %v, %v; want mode 0600", info, err)
	}
	first.Printf("%s", strings.Repeat("x", maxLogSize))
	if err := os.WriteFile(d.LogFile()+".1", []byte("older\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	second := testLog(t, d)
	second.Asked("second")
	first.Finished("", 0) // still running: its lines go on in the new file
	full, _ := os.ReadFile(d.LogFile() + ".1")
	now, _ := os.ReadFile(d.LogFile())
	if !strings.Contains(string(full), "you ran: first") || strings.Contains(string(full), "older") || strings.Count(string(now), "\n") != 2 {
		t.Errorf("after rotating, relup.log.1 has %d bytes and relup.log is %q", len(full), now)
	}
	actions, err := ReadLog(d, "")
	if err != nil || len(actions) != 2 {
		t.Errorf("ReadLog() = %d actions, %v; want 2, from both files", len(actions), err)
	}
}

func TestLogLines(t *testing.T) {
	for _, tt := range []struct{ text, want string }{
		{"link /home/me/.local/bin/zen", "link ~/.local/bin/zen"},
		{"/mnt/home/me/x /home/me/y", "/mnt/home/me/x ~/y"},
		{"two\nlines\x1b[31m", "two lines[31m"},
		{"Get https://h/p?a=b&c: refused", "Get https://h/p refused"},
		{"the secret is hush", "the secret is (hidden)"},
		{`the secret is "hu\"sh"`, `the secret is "(hidden)"`},
	} {
		d := Dirs{State: filepath.Join(t.TempDir(), "relup")}
		l := testLog(t, d)
		l.Hide("hush")
		l.Hide(`hu"sh`)
		l.Printf("%s", tt.text)
		data, err := os.ReadFile(d.LogFile())
		if err != nil {
			t.Fatal(err)
		}
		if _, got, _ := strings.Cut(string(data), "] "); got != tt.want+"\n" || !strings.HasPrefix(string(data), "2026-12-22 14:56:41 [") {
			t.Errorf("Printf(%q) wrote %q, want %q", tt.text, data, tt.want)
		}
	}
}

func TestLogChange(t *testing.T) {
	d := Dirs{State: filepath.Join(t.TempDir(), "relup")}
	l := testLog(t, d).For("zen")
	for _, err := range []error{nil, fs.ErrNotExist, errors.New("no")} {
		if got := l.Change("delete", "icon x", func() error { return err }); !errors.Is(got, err) {
			t.Errorf("Change() = %v, want %v", got, err)
		}
	}
	data, _ := os.ReadFile(d.LogFile())
	for _, want := range []string{"zen: deleting icon x\n", "zen: deleted icon x\n", "zen: icon x was gone already\n", "zen: deleting icon x failed: no\n"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("the log has no %q:\n%s", want, data)
		}
	}
	// No log: the change is made all the same.
	made := false
	if err := (*Log)(nil).For("zen").Change("create", "x", func() error { made = true; return nil }); err != nil || !made {
		t.Errorf("Change() without a log = %v, made %v", err, made)
	}
}

func FuzzReadLog(f *testing.F) {
	f.Add("2026-12-22 14:56:41 [7281] you ran: x\n2026-12-22 14:56:41 [7281] zen: is called zed from now on\njunk", "zed")
	f.Fuzz(func(t *testing.T, text, program string) {
		d := Dirs{State: t.TempDir()}
		if err := os.WriteFile(d.LogFile(), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := ReadLog(d, program); err != nil {
			t.Errorf("ReadLog(%q, %q) = %v", text, program, err)
		}
	})
}
