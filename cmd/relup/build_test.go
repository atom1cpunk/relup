package main

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestBuildStampsVersion builds relup the way a release is built (GO-PLAN.md
// §8), from a copy of this module in a new git repository, and checks what
// --version says: the version at an exact tag, a development build at a later
// commit and with changed files (13e.9).
func TestBuildStampsVersion(t *testing.T) {
	if testing.Short() {
		t.Skip("builds relup three times")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("needs git")
	}
	repo := t.TempDir()
	copyModule(t, filepath.Join("..", ".."), repo)
	bin := filepath.Join(t.TempDir(), "relup") // outside the repository, so it doesn't make it dirty

	git := func(args ...string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(),
			"GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
			"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.invalid",
			"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.invalid")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	versionOutput := func() string {
		t.Helper()
		build := exec.CommandContext(t.Context(), "go", "build", "-buildvcs=true", "-trimpath",
			"-ldflags", "-s -w", "-o", bin, "./cmd/relup")
		build.Dir = repo
		build.Env = append(os.Environ(), "CGO_ENABLED=0", "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
		if out, err := build.CombinedOutput(); err != nil {
			t.Fatalf("go build: %v\n%s", err, out)
		}
		out, err := exec.CommandContext(t.Context(), bin, "--version").Output()
		if err != nil {
			t.Fatalf("relup --version: %v", err)
		}
		return string(out)
	}

	git("init", "--quiet")
	git("add", ".")
	git("commit", "--quiet", "-m", "first")
	git("tag", "v0.5.0-alpha.1")
	if got, want := versionOutput(), "relup 0.5.0-alpha.1\n"; got != want {
		t.Errorf("at the tag: relup --version = %q, want %q", got, want)
	}

	git("commit", "--quiet", "--allow-empty", "-m", "second")
	if got, want := versionOutput(), "relup development build v0.5.0-alpha.1.0."; !strings.HasPrefix(got, want) {
		t.Errorf("after the tag: relup --version = %q, want it to start with %q", got, want)
	}

	git("checkout", "--quiet", "v0.5.0-alpha.1")
	if err := os.WriteFile(filepath.Join(repo, "changed.txt"), []byte("changed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, want := versionOutput(), "relup development build v0.5.0-alpha.1+dirty\n"; got != want {
		t.Errorf("at the tag with a changed file: relup --version = %q, want %q", got, want)
	}
}

// copyModule copies the module's Go source files (without tests), go.mod and
// go.sum from src to dst.
func copyModule(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != src && (strings.HasPrefix(d.Name(), ".") || d.Name() == "testdata") {
				return filepath.SkipDir
			}
			return nil
		}
		base := d.Name()
		source := strings.HasSuffix(base, ".go") && !strings.HasSuffix(base, "_test.go")
		if !source && base != "go.mod" && base != "go.sum" {
			return nil
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o600)
	})
	if err != nil {
		t.Fatalf("copying the module: %v", err)
	}
}
