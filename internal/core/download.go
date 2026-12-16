package core

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/atom1cpunk/relup/internal/github"
)

// LocalName is the name a release file is saved under (GO-PLAN.md, 15.1):
// "download" with the ending that says what it is (".rpm", ".pkg.tar.zst",
// ".AppImage", ".tar.gz" …), so the package tools and the unpacker read
// it, and nothing else from GitHub's name. A plain program is "download".
// ok is false for an ending that is no program here (4d.1); which file is
// a program at all is ChooseFile's decision. The endings are kindOf's, so
// any file ChooseFile can choose has a local name.
func LocalName(assetName string) (name string, ok bool) {
	kind, _, ending := kindOf(strings.ToLower(assetName))
	if kind == NoKind {
		return "", false
	}
	return "download" + ending, true
}

// Download downloads a release's program file, a, of the repository with
// ID repoID, into a new folder of its own inside tmp, the run's temp folder
// (15.10), under its LocalName, and returns its path. It goes by the
// file's ID (github.Session.DownloadFile), so the file is the one whose
// details were read. Verifying and installing use that file, never a
// second download (6a.4). A failed download leaves nothing in tmp. tmp
// must be an absolute path: an empty one would mean /tmp.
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
	if err := s.DownloadFile(ctx, repoID, a, dir, name); err != nil {
		_ = os.Remove(dir)
		return "", err
	}
	return filepath.Join(dir, name), nil
}
