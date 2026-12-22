package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/atom1cpunk/relup/internal/github"
)

// LocalName is the name a release file is saved under:
// "download" with the ending that says what it is (".rpm", ".pkg.tar.zst",
// ".AppImage", ".tar.gz" …), so the package tools and the unpacker read
// it, and nothing else from GitHub's name. A plain program is "download".
// ok is false for an ending that is no program here; which file is
// a program at all is ChooseFile's decision. The endings are kindOf's, so
// any file ChooseFile can choose has a local name.
func LocalName(assetName string) (name string, ok bool) {
	kind, _, ending := kindOf(strings.ToLower(assetName))
	if kind == NoKind {
		return "", false
	}
	return "download" + ending, true
}

// ErrDigest reports a downloaded file that isn't the one GitHub lists: its
// SHA-256 isn't GitHub's digest for it.
var ErrDigest = errors.New("the downloaded file isn't the one GitHub lists (its SHA-256 differs)")

// Download downloads a release's program file, a, of the repository with
// ID repoID, into a new folder of its own inside tmp, the run's temp folder,
// under its LocalName, and returns its path. The file is the one GitHub
// lists: it's asked for by its ID, and its SHA-256 must be a's digest
// (ErrDigest); when GitHub has none (a.Digest is empty), only its size is
// checked. Installing uses that file, never a second download. A failed
// download leaves nothing in tmp. tmp must be an absolute path: an empty
// one would mean /tmp.
func Download(ctx context.Context, s *github.Session, tmp string, repoID int64, a github.Asset) (path string, err error) {
	if !filepath.IsAbs(tmp) {
		return "", fmt.Errorf("saving a download: the run's temp folder %q isn't an absolute path", tmp)
	}
	name, ok := LocalName(a.Name)
	if !ok {
		return "", fmt.Errorf("%s isn't a program file", a.Name)
	}
	dir, err := os.MkdirTemp(tmp, "file-") // 0700
	if err != nil {
		return "", fmt.Errorf("saving a download: %w", err)
	}
	defer func() {
		if err != nil {
			_ = os.RemoveAll(dir)
		}
	}()
	if err := s.DownloadFile(ctx, repoID, a, dir, name); err != nil {
		return "", err
	}
	path = filepath.Join(dir, name)
	if a.Digest == "" {
		return path, nil
	}
	sum, err := sha256File(ctx, path)
	if err != nil {
		return "", fmt.Errorf("checking %s: %w", a.Name, err)
	}
	if !strings.EqualFold(a.Digest, "sha256:"+sum) {
		return "", fmt.Errorf("%s: %w", a.Name, ErrDigest)
	}
	return path, nil
}

// sha256File returns the SHA-256 of the file at path, in hex. A stop (ctx
// canceled) ends it with the stop's cause: a large file takes seconds.
func sha256File(ctx context.Context, path string) (string, error) {
	f, err := os.Open(path) //nolint:gosec // G304: a path relup chose
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	for {
		if ctx.Err() != nil {
			return "", context.Cause(ctx)
		}
		_, err := io.CopyN(h, f, 1<<20)
		if errors.Is(err, io.EOF) {
			return hex.EncodeToString(h.Sum(nil)), nil
		}
		if err != nil {
			return "", err
		}
	}
}
