package core

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/atom1cpunk/relup/internal/fetch"
	"github.com/atom1cpunk/relup/internal/github"
)

// LocalName is the name a release file is saved under (GO-PLAN.md, 15.1):
// "download" with the ending that says what it is (".rpm", ".pkg.tar.zst",
// ".AppImage", ".tar.gz" …), so the package tools and the unpacker read
// it, and nothing else from GitHub's name. A plain program is "download".
// ok is false for an ending that is no program here (4d.1); which file is
// a program at all is ChooseFile's decision.
func LocalName(assetName string) (name string, ok bool) {
	lower := strings.ToLower(assetName)
	switch kind, _ := kindOf(lower); kind {
	case Plain:
		return "download", true
	case AppImage:
		return "download.AppImage", true
	case Package, Archive:
		for _, ext := range []string{
			".rpm", ".deb", ".pkg.tar.zst", ".pkg.tar.xz",
			".tar.gz", ".tgz", ".tar.xz", ".txz", ".tar.bz2", ".tbz2", ".tar.zst", ".tzst", ".tar", ".zip",
		} {
			if strings.HasSuffix(lower, ext) {
				return "download" + ext, true
			}
		}
	}
	return "", false
}

// Download downloads a release's program file into a new folder of its own
// inside tmp, the run's temp folder (15.10), under its LocalName, and
// returns its path. Verifying and installing use that file, never a second
// download (6a.4). A failed download leaves nothing in tmp.
func Download(ctx context.Context, f *fetch.Client, tmp string, a github.Asset) (path string, err error) {
	name, ok := LocalName(a.Name)
	if !ok {
		return "", fmt.Errorf("%s isn't a program file", a.Name)
	}
	dir, err := os.MkdirTemp(tmp, "file-") // 0700
	if err != nil {
		return "", fmt.Errorf("saving a download: %w", err)
	}
	if err := f.DownloadFile(ctx, a.URL, a.Size, dir, name); err != nil {
		_ = os.Remove(dir)
		return "", err
	}
	return filepath.Join(dir, name), nil
}
