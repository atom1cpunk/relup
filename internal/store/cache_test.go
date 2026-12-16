package store

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
)

func TestCache(t *testing.T) {
	c := NewCache(filepath.Join(t.TempDir(), "github"))
	if _, ok := c.Get("/repositories/1/releases"); ok {
		t.Error("Get() on an empty cache found an answer")
	}
	saved := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	want := Answer{ETag: `W/"abc"`, Saved: saved, Body: []byte(`[{"tag_name":"v1"}]`)}
	if err := c.Put("/repositories/1/releases", want); err != nil {
		t.Fatalf("Put() returned error %v", err)
	}
	got, ok := c.Get("/repositories/1/releases")
	if !ok {
		t.Fatal("Get() after Put() found nothing")
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("Get() differs (-want +got):\n%s", diff)
	}
	if _, ok := c.Get("/repositories/2/releases"); ok {
		t.Error("Get() of another key found an answer")
	}
	if got, want := mode(t, c.file("/repositories/1/releases")), os.FileMode(0o600); got != want {
		t.Errorf("a saved answer has mode %v, want %v", got, want)
	}

	// A damaged file is no answer.
	if err := os.WriteFile(c.file("/repositories/1/releases"), []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := c.Get("/repositories/1/releases"); ok {
		t.Error("Get() of a damaged file found an answer")
	}

	if err := c.Put("/repositories/1/releases", want); err != nil {
		t.Fatal(err)
	}
	if err := c.Delete("/repositories/1/releases"); err != nil {
		t.Errorf("Delete() returned error %v", err)
	}
	if _, ok := c.Get("/repositories/1/releases"); ok {
		t.Error("Get() after Delete() found an answer")
	}
	if err := c.Delete("/repositories/1/releases"); err != nil {
		t.Errorf("Delete() of no answer returned error %v", err)
	}
}

func TestCacheClean(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "github")
	c := NewCache(dir)
	now := time.Now()
	for _, key := range []string{"old", "new"} {
		if err := c.Put(key, Answer{ETag: key}); err != nil {
			t.Fatal(err)
		}
	}
	old := now.Add(-31 * 24 * time.Hour)
	if err := os.Chtimes(c.file("old"), old, old); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "stray.txt"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	// Another run's temporary file, about to be renamed, stays; one left
	// by a crash goes.
	writing := "." + filepath.Base(c.file("x")) + ".tmp-1"
	crashed := "." + filepath.Base(c.file("y")) + ".tmp-2"
	for _, n := range []string{writing, crashed} {
		if err := os.WriteFile(filepath.Join(dir, n), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	minuteAgo, hourAgo := now.Add(-time.Minute), now.Add(-61*time.Minute)
	if err := os.Chtimes(filepath.Join(dir, writing), minuteAgo, minuteAgo); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(filepath.Join(dir, crashed), hourAgo, hourAgo); err != nil {
		t.Fatal(err)
	}
	if err := c.Clean(now, 30*24*time.Hour); err != nil {
		t.Fatalf("Clean() returned error %v", err)
	}
	if _, ok := c.Get("old"); ok {
		t.Error("Clean() kept an answer unused for 31 days")
	}
	if _, ok := c.Get("new"); !ok {
		t.Error("Clean() removed a new answer")
	}
	if diff := cmp.Diff([]string{writing, filepath.Base(c.file("new"))}, list(t, dir), cmpopts.SortSlices(func(a, b string) bool { return a < b })); diff != "" {
		t.Errorf("after Clean() the cache differs (-want +got):\n%s", diff)
	}
	if err := NewCache(filepath.Join(t.TempDir(), "missing")).Clean(now, time.Hour); err != nil {
		t.Errorf("Clean() of a missing cache returned error %v", err)
	}
}
