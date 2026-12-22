package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atom1cpunk/relup/internal/fetch"
	"github.com/atom1cpunk/relup/internal/github"
	"github.com/atom1cpunk/relup/internal/github/githubtest"
	"github.com/atom1cpunk/relup/internal/store"
)

func TestLocalName(t *testing.T) {
	tests := []struct {
		asset  string
		want   string
		wantOK bool
	}{
		{"ripgrep-14.1.1-x86_64-unknown-linux-musl.tar.gz", "download.tar.gz", true},
		{"KeePassXC-2.8.0-1-x86_64.AppImage", "download.AppImage", true},
		{"Bitwarden-2026.11.0-x86_64.rpm", "download.rpm", true},
		{"bat_0.25.0_amd64.deb", "download.deb", true},
		{"app-1.0-1-x86_64.pkg.tar.zst", "download.pkg.tar.zst", true},
		{"APP.TGZ", "download.tgz", true},
		{"app.zip", "download.zip", true},
		{"caligula-x86_64-linux", "download", true},
		{"app-1.2.3", "download", true},
		{"app;rm -rf ~.tar.gz", "download.tar.gz", true}, // nothing of GitHub's name but the ending
		{"SHA256SUMS.asc", "", false},
		{"app.exe", "", false},
		{"app-1.0.src.rpm", "", false},
	}
	for _, tt := range tests {
		got, ok := LocalName(tt.asset)
		if got != tt.want || ok != tt.wantOK {
			t.Errorf("LocalName(%q) = %q, %v; want %q, %v", tt.asset, got, ok, tt.want, tt.wantOK)
		}
	}
}

// downloadFake returns a fake GitHub with one release of two files, a
// session allowed to download from it, and the files as listed.
func downloadFake(t *testing.T) (*githubtest.Server, *github.Session, []github.Asset) {
	t.Helper()
	s := githubtest.NewServer(t)
	repo := githubtest.Repo{ID: 1, Owner: "o", Name: "app", Releases: []githubtest.Release{{
		ID: 10, TagName: "v1.0",
		Assets: []githubtest.Asset{
			{ID: 100, Name: "app-1.0-x86_64.AppImage", Data: []byte("appimage")},
			{ID: 101, Name: "app-1.0-aarch64.AppImage", Data: []byte("arm")},
		},
	}}}
	s.AddRepo(repo)
	host := func(addr string) string { u, _ := url.Parse(addr); return u.Host }
	f := fetch.New(fetch.Options{
		Hosts:   fetch.Hosts{API: host(s.URL), Downloads: []string{host(s.AssetsURL)}},
		RootCAs: s.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs,
	})
	var assets []github.Asset
	for _, a := range repo.Releases[0].Assets {
		assets = append(assets, github.Asset{ID: a.ID, Name: a.Name, Size: int64(len(a.Data))})
	}
	return s, github.NewSession(f, store.NewCache(t.TempDir()), time.Now(), 0), assets
}

// TestDownload downloads two files with the same local name into the run's
// temp folder: each gets its own folder, and both are gone when the run's
// temp folder is removed.
func TestDownload(t *testing.T) {
	_, f, assets := downloadFake(t)
	dirs, err := store.XDGDirs(func(string) string { return "" }, t.TempDir(), "relup")
	if err != nil {
		t.Fatal(err)
	}
	lock, err := store.AcquireLock(t.Context(), dirs.LockFile(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Release() }()
	tmp, remove, err := lock.NewTempDir(dirs.TempRoot())
	if err != nil {
		t.Fatal(err)
	}

	var paths []string
	for _, a := range assets {
		path, err := Download(t.Context(), f, tmp, 1, a)
		if err != nil {
			t.Fatalf("Download(%s) returned error %v", a.Name, err)
		}
		paths = append(paths, path)
	}
	for i, want := range []string{"appimage", "arm"} {
		if filepath.Base(paths[i]) != "download.AppImage" || filepath.Dir(filepath.Dir(paths[i])) != tmp {
			t.Errorf("Download() saved %s, want download.AppImage in a folder of its own in %s", paths[i], tmp)
		}
		if got, err := os.ReadFile(paths[i]); err != nil || string(got) != want {
			t.Errorf("%s holds %q, %v; want %q", paths[i], got, err, want)
		}
	}
	if paths[0] == paths[1] {
		t.Errorf("two downloads share the path %s", paths[0])
	}
	if err := remove(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(tmp); !os.IsNotExist(err) {
		t.Errorf("the run's temp folder is still there: %v", err)
	}
}

// TestDownloadFails checks that a failed download, or a file that is no
// program, leaves nothing in the run's temp folder.
func TestDownloadFails(t *testing.T) {
	_, f, assets := downloadFake(t)
	wrongSize := assets[0]
	wrongSize.Size++
	notProgram := assets[0]
	notProgram.Name = "app.exe"
	gone := assets[0]
	gone.ID = 999
	for _, a := range []github.Asset{wrongSize, notProgram, gone} {
		tmp := t.TempDir()
		if path, err := Download(t.Context(), f, tmp, 1, a); err == nil {
			t.Errorf("Download(%s, size %d) = %s, want an error", a.Name, a.Size, path)
		}
		if entries, _ := os.ReadDir(tmp); len(entries) != 0 {
			t.Errorf("a failed Download(%s) left %v", a.Name, entries)
		}
	}
}

// TestDownloadDigest checks that a file is accepted only when its SHA-256 is
// the digest GitHub lists, whatever its size, and that a refused one is
// deleted. Without a digest, as on older releases, it's accepted.
func TestDownloadDigest(t *testing.T) {
	_, f, assets := downloadFake(t)
	sum := sha256.Sum256([]byte("appimage"))
	right := "sha256:" + hex.EncodeToString(sum[:])
	other := sha256.Sum256([]byte("appimagE")) // the same size
	tests := []struct {
		name, digest string
		want         error
	}{
		{"GitHub's digest", right, nil},
		{"in capitals", strings.ToUpper(right), nil},
		{"none", "", nil},
		{"another file's", "sha256:" + hex.EncodeToString(other[:]), ErrDigest},
		{"another kind of digest", "sha512:" + hex.EncodeToString(sum[:]), ErrDigest},
		{"cut short", right[:len(right)-1], ErrDigest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := assets[0]
			a.Digest = tt.digest
			tmp := t.TempDir()
			path, err := Download(t.Context(), f, tmp, 1, a)
			if !errors.Is(err, tt.want) || (err == nil) != (path != "") {
				t.Fatalf("Download() with digest %q = %q, %v; want error %v", tt.digest, path, err, tt.want)
			}
			if entries, _ := os.ReadDir(tmp); err != nil && len(entries) != 0 {
				t.Errorf("a refused download left %v", entries)
			}
		})
	}
}

// TestSHA256FileStopped checks that a stop ends the check of a downloaded
// file, with the stop's cause.
func TestSHA256FileStopped(t *testing.T) {
	path := filepath.Join(t.TempDir(), "download")
	if err := os.WriteFile(path, []byte("app"), 0o600); err != nil {
		t.Fatal(err)
	}
	stop := errors.New("stopped by interrupt")
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(stop)
	if sum, err := sha256File(ctx, path); !errors.Is(err, stop) || sum != "" {
		t.Errorf("sha256File() after a stop = %q, %v; want the stop's cause", sum, err)
	}
}

// TestDownloadTempFolder checks that the run's temp folder must be an
// absolute path: os.MkdirTemp would take an empty one as /tmp, which Fedora
// keeps in memory.
func TestDownloadTempFolder(t *testing.T) {
	s, f, assets := downloadFake(t)
	t.Chdir(t.TempDir())
	for _, tmp := range []string{"", "tmp"} {
		if path, err := Download(t.Context(), f, tmp, 1, assets[0]); err == nil {
			_ = os.RemoveAll(filepath.Dir(path))
			t.Errorf("Download() into %q = %s, want an error", tmp, path)
		}
	}
	if reqs := s.Requests(); len(reqs) != 0 {
		t.Errorf("Download() into a folder that isn't one made requests: %+v", reqs)
	}
}
