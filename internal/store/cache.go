package store

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// An Answer is a GitHub answer saved for conditional requests (GO-PLAN.md,
// 3b): asked again with its ETag, an unchanged answer costs nothing with a
// token.
type Answer struct {
	ETag  string    `json:"etag"`
	Saved time.Time `json:"saved"` // when GitHub last confirmed it
	Body  []byte    `json:"body"`
}

// A Cache is the folder of saved answers. It can be deleted at any time,
// and runs that only read write to it too: every file is replaced whole, so
// it needs no lock.
type Cache struct {
	dir string
}

// NewCache returns the cache in dir (Dirs.GitHubCache).
func NewCache(dir string) *Cache { return &Cache{dir: dir} }

// file returns the file holding key's answer: a hash, so any key (an API
// path with its query) makes a plain file name.
func (c *Cache) file(key string) string {
	sum := sha256.Sum256([]byte(key))
	return filepath.Join(c.dir, hex.EncodeToString(sum[:16])+".json")
}

// Get returns the answer saved for key. A missing or unreadable one is
// reported as none.
func (c *Cache) Get(key string) (Answer, bool) {
	data, err := readFile(c.file(key))
	if err != nil {
		return Answer{}, false
	}
	var saved struct {
		Key string `json:"key"`
		Answer
	}
	if err := json.Unmarshal(data, &saved); err != nil || saved.Key != key {
		return Answer{}, false
	}
	return saved.Answer, true
}

// Put saves a for key.
func (c *Cache) Put(key string, a Answer) error {
	if err := MkdirPrivate(c.dir); err != nil {
		return err
	}
	data, err := json.Marshal(struct {
		Key string `json:"key"`
		Answer
	}{key, a})
	if err != nil {
		return fmt.Errorf("saving a GitHub answer: %w", err)
	}
	return WriteFile(c.file(key), data)
}

// Delete removes key's answer, if one is saved: one that turned out to be
// unusable, so it's never sent back as unchanged.
func (c *Cache) Delete(key string) error {
	if err := os.Remove(c.file(key)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("deleting a saved GitHub answer: %w", err)
	}
	return nil
}

// Clean removes answers not saved for maxAge (3b.5: 30 days), and any file
// that isn't an answer.
func (c *Cache) Clean(now time.Time, maxAge time.Duration) error {
	const staleTemp = time.Hour
	entries, err := os.ReadDir(c.dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("cleaning the GitHub cache: %w", err)
	}
	var errs []error
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			continue
		}
		age := now.Sub(info.ModTime())
		if isTemp(e.Name()) {
			// Another run may be about to rename it (list and check take
			// no lock): only one left by a crash goes.
			if age > staleTemp {
				errs = append(errs, removeAll(filepath.Join(c.dir, e.Name())))
			}
			continue
		}
		if !strings.HasSuffix(e.Name(), ".json") || !info.Mode().IsRegular() || age > maxAge {
			errs = append(errs, removeAll(filepath.Join(c.dir, e.Name())))
		}
	}
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("cleaning the GitHub cache: %w", err)
	}
	return nil
}

// isTemp reports whether name is WriteFile's temporary file.
func isTemp(name string) bool {
	return strings.HasPrefix(name, ".") && strings.Contains(name, ".tmp-")
}
