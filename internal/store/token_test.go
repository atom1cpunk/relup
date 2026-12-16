package store

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

const testToken = "github_pat_11ABCDEFG0123456789_abcdefghijklmnopqrstuvwxyz"

func TestToken(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config", "relup", "token")
	if _, err := ReadToken(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("ReadToken() with no file = %v, want os.ErrNotExist", err)
	}
	if err := SaveToken(path, testToken); err != nil {
		t.Fatalf("SaveToken() returned error %v", err)
	}
	if got, want := mode(t, path), os.FileMode(0o600); got != want {
		t.Errorf("the token file has mode %v, want %v", got, want)
	}
	got, err := ReadToken(path)
	if err != nil || got != testToken {
		t.Errorf("ReadToken() = %q, %v; want the saved token", got, err)
	}
	if removed, err := RemoveToken(path); !removed || err != nil {
		t.Errorf("RemoveToken() = %v, %v; want true, nil", removed, err)
	}
	if removed, err := RemoveToken(path); removed || err != nil {
		t.Errorf("RemoveToken() with no file = %v, %v; want false, nil", removed, err)
	}
	if _, err := ReadToken(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("ReadToken() after RemoveToken() = %v, want os.ErrNotExist", err)
	}
}

func TestReadTokenRefused(t *testing.T) {
	tests := []struct {
		name    string
		make    func(t *testing.T, path string)
		wantFix string
	}{
		{"readable by others", func(t *testing.T, path string) {
			writeRaw(t, path, testToken)
			if err := os.Chmod(path, 0o644); err != nil {
				t.Fatal(err)
			}
		}, "chmod 600 "},
		{"readable by the group", func(t *testing.T, path string) {
			writeRaw(t, path, testToken)
			if err := os.Chmod(path, 0o640); err != nil {
				t.Fatal(err)
			}
		}, "chmod 600 "},
		{"a symbolic link", func(t *testing.T, path string) {
			target := path + ".real"
			writeRaw(t, target, testToken)
			if err := os.Symlink(target, path); err != nil {
				t.Fatal(err)
			}
		}, "save the token again"},
		{"a folder", func(t *testing.T, path string) {
			if err := os.MkdirAll(path, 0o700); err != nil {
				t.Fatal(err)
			}
		}, "save the token again"},
		{"a pipe", func(t *testing.T, path string) {
			if err := syscall.Mkfifo(path, 0o600); err != nil {
				t.Fatal(err)
			}
		}, "save the token again"},
		{"empty", func(t *testing.T, path string) { writeRaw(t, path, "\n") }, "save the token again"},
		{"with a space", func(t *testing.T, path string) { writeRaw(t, path, "two words") }, "save the token again"},
		{"with a line break inside", func(t *testing.T, path string) { writeRaw(t, path, "abc\nX-Injected: 1") }, "save the token again"},
		{"too large", func(t *testing.T, path string) { writeRaw(t, path, strings.Repeat("a", maxTokenSize+1)) }, "save the token again"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "token")
			tt.make(t, path)
			got, err := ReadToken(path)
			var refused *TokenFileError
			if !errors.As(err, &refused) || got != "" {
				t.Fatalf("ReadToken() = %q, %v; want a TokenFileError", got, err)
			}
			if !strings.Contains(err.Error(), tt.wantFix) {
				t.Errorf("ReadToken() error %q doesn't say %q", err, tt.wantFix)
			}
			if strings.Contains(err.Error(), testToken) {
				t.Errorf("ReadToken() error %q includes the token", err)
			}
		})
	}
}

func TestSaveTokenRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "token")
	for _, token := range []string{"", "two words", "line\nbreak", "tab\there", "é"} {
		if err := SaveToken(path, token); err == nil {
			t.Errorf("SaveToken(%q) succeeded, want an error", token)
		}
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a refused SaveToken() left a file (%v)", err)
	}
}

// TestSaveTokenTooLong checks that a token is saved only if ReadToken can
// read it back.
func TestSaveTokenTooLong(t *testing.T) {
	path := filepath.Join(t.TempDir(), "token")
	longest := strings.Repeat("a", maxTokenSize-1)
	if err := SaveToken(path, longest); err != nil {
		t.Fatalf("SaveToken() of %d bytes returned error %v", len(longest), err)
	}
	if got, err := ReadToken(path); err != nil || got != longest {
		t.Errorf("ReadToken() of the longest token = %d bytes, %v; want it back", len(got), err)
	}
	if err := SaveToken(path, longest+"a"); err == nil || !strings.Contains(err.Error(), "too long") {
		t.Errorf("SaveToken() of %d bytes = %v, want too long", maxTokenSize, err)
	}
}
