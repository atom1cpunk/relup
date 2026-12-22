package install

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/klauspost/compress/zstd"

	"github.com/atom1cpunk/relup/internal/system"
)

// tools are the system's own: xz is one of them.
var tools = system.NewTools("/")

// xzOf compresses data with the system's xz and the options args.
func xzOf(t *testing.T, data []byte, args ...string) []byte {
	t.Helper()
	path, err := tools.Path("xz")
	if err != nil {
		t.Skip(err)
	}
	cmd := exec.CommandContext(t.Context(), path, append(args, "--stdout")...)
	cmd.Stdin = bytes.NewReader(data)
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// An entry is one entry of a test archive.
type entry struct {
	name string
	mode fs.FileMode // with ModeDir or ModeSymlink for those
	body string      // the target, for a link
	hard bool        // a hard link to body
	kind byte        // another tar type
}

func tarOf(t *testing.T, entries []entry) []byte {
	t.Helper()
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	for _, e := range entries {
		h := &tar.Header{Name: e.name, Mode: int64(e.mode.Perm()), Typeflag: tar.TypeReg}
		switch {
		case e.kind != 0:
			h.Typeflag = e.kind
		case e.hard:
			h.Typeflag, h.Linkname = tar.TypeLink, e.body
		case e.mode.IsDir():
			h.Typeflag = tar.TypeDir
		case e.mode&fs.ModeSymlink != 0:
			h.Typeflag, h.Linkname = tar.TypeSymlink, e.body
		default:
			h.Size = int64(len(e.body))
		}
		if err := w.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Size > 0 {
			if _, err := io.WriteString(w, e.body); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func zipOf(t *testing.T, entries []entry) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, e := range entries {
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		h.SetMode(e.mode)
		f, err := w.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(f, e.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func compress(t *testing.T, data []byte, open func(io.Writer) (io.WriteCloser, error)) []byte {
	t.Helper()
	var b bytes.Buffer
	w, err := open(&b)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func save(t *testing.T, ending string, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "download"+ending)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// tree lists what's in dir: a file's mode and content, a link's target.
func tree(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || path == dir {
			return err
		}
		name, _ := filepath.Rel(dir, path)
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case d.IsDir():
			out[name] = "folder"
		case info.Mode()&fs.ModeSymlink != 0:
			target, err := os.Readlink(path)
			out[name] = "-> " + target
			return err
		default:
			data, err := os.ReadFile(path)
			out[name] = info.Mode().String() + " " + string(data)
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestUnpack(t *testing.T) {
	entries := []entry{
		{name: "app/", mode: fs.ModeDir | 0o500}, // read-only in the archive
		{name: "app/run", mode: 0o4755, body: "program"},
		{name: "app/lib/data.txt", mode: 0o600, body: "data"}, // its folder isn't listed
		{name: "app/link", mode: fs.ModeSymlink | 0o777, body: "lib/data.txt"},
		{name: "app/twice", mode: 0o644, body: "first"},
		{name: "app/twice", mode: 0o644, body: "second"},
	}
	want := map[string]string{
		"app": "folder", "app/run": "-rwxr-xr-x program", "app/lib": "folder", "app/lib/data.txt": "-rw-r--r-- data",
		"app/link": "-> lib/data.txt", "app/twice": "-rw-r--r-- second",
	}
	plain := tarOf(t, entries)
	gz := compress(t, plain, func(w io.Writer) (io.WriteCloser, error) { return gzip.NewWriter(w), nil })
	xzd := xzOf(t, plain)
	zst := compress(t, plain, func(w io.Writer) (io.WriteCloser, error) { return zstd.NewWriter(w) })
	bz2, err := os.ReadFile("testdata/app.tar.bz2")
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		ending string
		data   []byte
	}{
		{".tar", plain}, {".tar.gz", gz}, {".tgz", gz}, {".tar.xz", xzd}, {".txz", xzd}, {".tar.xz", xzOf(t, plain, "--x86", "--lzma2=preset=6")},
		{".tar.zst", zst}, {".tzst", zst}, {".zip", zipOf(t, entries)}, {".tar.bz2", bz2}, {".tbz2", bz2},
	} {
		t.Run(tt.ending, func(t *testing.T) {
			dir := t.TempDir()
			if err := Unpack(t.Context(), tools, save(t, tt.ending, tt.data), dir); err != nil {
				t.Fatalf("Unpack() = %v", err)
			}
			if diff := cmp.Diff(want, tree(t, dir)); diff != "" {
				t.Errorf("Unpack() left (-want +got):\n%s", diff)
			}
		})
	}
}

// TestUnpackOutside checks that an archive can't write outside its folder,
// or make anything but files, folders and links.
func TestUnpackOutside(t *testing.T) {
	tests := []struct {
		name    string
		entries func(outside string) []entry
		tarOnly bool
	}{
		{"a name with ..", func(string) []entry { return []entry{{name: "app/../../planted", mode: 0o644, body: "x"}} }, false},
		{"an absolute name", func(o string) []entry { return []entry{{name: o + "/planted", mode: 0o644, body: "x"}} }, false},
		{"a folder outside", func(string) []entry { return []entry{{name: "../planted/", mode: fs.ModeDir | 0o755}} }, false},
		{"through an absolute link", func(o string) []entry {
			return []entry{{name: "l", mode: fs.ModeSymlink | 0o777, body: o}, {name: "l/planted", mode: 0o644, body: "x"}}
		}, false},
		{"through a relative link", func(string) []entry {
			return []entry{{name: "l", mode: fs.ModeSymlink | 0o777, body: ".."}, {name: "l/planted", mode: 0o644, body: "x"}}
		}, false},
		{"a hard link to a file outside", func(o string) []entry { return []entry{{name: "h", body: o + "/secret", hard: true}} }, true},
		{"a pipe", func(string) []entry { return []entry{{name: "p", kind: tar.TypeFifo}} }, true},
		{"a device", func(string) []entry { return []entry{{name: "d", kind: tar.TypeChar}} }, true},
	}
	for _, tt := range tests {
		for _, ending := range []string{".tar", ".zip"} {
			if ending == ".zip" && tt.tarOnly {
				continue
			}
			t.Run(tt.name+ending, func(t *testing.T) {
				outside := t.TempDir()
				if err := os.WriteFile(filepath.Join(outside, "secret"), []byte("s"), 0o600); err != nil {
					t.Fatal(err)
				}
				dir := filepath.Join(outside, "unpacked")
				if err := os.Mkdir(dir, 0o700); err != nil {
					t.Fatal(err)
				}
				data := tarOf
				if ending == ".zip" {
					data = zipOf
				}
				if err := Unpack(t.Context(), tools, save(t, ending, data(t, tt.entries(outside))), dir); err == nil {
					t.Error("Unpack() = nil, want an error")
				}
				left, err := os.ReadDir(outside)
				if err != nil || len(left) != 2 {
					t.Errorf("outside the folder: %v, %v; want only what was there", left, err)
				}
			})
		}
	}
}

// TestUnpackBroken checks that an archive cut short is an error, never a
// program with files missing.
func TestUnpackBroken(t *testing.T) {
	body := string(bytes.Repeat([]byte("0123456789abcdef"), 4096))
	plain := tarOf(t, []entry{{name: "run", mode: 0o755, body: body}})
	gz := compress(t, plain, func(w io.Writer) (io.WriteCloser, error) { return gzip.NewWriter(w), nil })
	for ending, data := range map[string][]byte{".tar": plain, ".tar.gz": gz, ".zip": zipOf(t, []entry{{name: "run", mode: 0o755, body: body}})} {
		if err := Unpack(t.Context(), tools, save(t, ending, data[:len(data)/2]), t.TempDir()); err == nil {
			t.Errorf("Unpack(half of a %s) = nil, want an error", ending)
		}
	}
	if err := Unpack(t.Context(), tools, save(t, ".rar", plain), t.TempDir()); err == nil {
		t.Error("Unpack(a .rar) = nil, want an error")
	}
}

// TestUnpackXzFails checks what's said for a damaged .tar.xz, and without
// xz; and that an archive refused halfway doesn't wait for xz.
func TestUnpackXzFails(t *testing.T) {
	good := xzOf(t, tarOf(t, []entry{{name: "run", mode: 0o755, body: "x"}}))
	damaged := bytes.Clone(good)
	damaged[len(damaged)-1] ^= 1 // the end, after the tar's own
	outside := xzOf(t, tarOf(t, []entry{{name: "../planted", mode: 0o755, body: "x"}, {name: "big", mode: 0o644, body: strings.Repeat("x", 8<<20)}}))
	for _, tt := range []struct {
		name  string
		tools *system.Tools
		data  []byte
		want  string
	}{
		{"damaged", tools, damaged, "xz"},
		{"cut short", tools, good[:len(good)/2], "xz"},
		{"no xz", system.NewTools("/", t.TempDir()), good, "xz isn't installed"},
		{"leading outside", tools, outside, "outside the archive's folder"},
	} {
		start := time.Now()
		if err := Unpack(t.Context(), tt.tools, save(t, ".tar.xz", tt.data), t.TempDir()); err == nil || !strings.Contains(err.Error(), tt.want) || time.Since(start) > 5*time.Second {
			t.Errorf("%s: Unpack() = %v in %v, want %q", tt.name, err, time.Since(start), tt.want)
		}
	}
}

func TestUnpackStopped(t *testing.T) {
	stop := errors.New("stopped by interrupt")
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(stop)
	entries := []entry{{name: "run", mode: 0o755, body: "x"}}
	for ending, data := range map[string][]byte{".tar": tarOf(t, entries), ".tar.xz": xzOf(t, tarOf(t, entries)), ".zip": zipOf(t, entries)} {
		dir := t.TempDir()
		if err := Unpack(ctx, tools, save(t, ending, data), dir); !errors.Is(err, stop) {
			t.Errorf("Unpack(%s) after a stop = %v, want the stop's cause", ending, err)
		}
		if got := tree(t, dir); len(got) != 0 {
			t.Errorf("Unpack(%s) after a stop left %v", ending, got)
		}
	}
}

func FuzzUnpack(f *testing.F) {
	f.Add([]byte("PK\x03\x04"), true)
	f.Add([]byte("app/run"), false)
	f.Fuzz(func(t *testing.T, data []byte, zipped bool) {
		ending := ".tar"
		if zipped {
			ending = ".zip"
		}
		outside := t.TempDir()
		dir := filepath.Join(outside, "unpacked")
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		_ = Unpack(t.Context(), tools, save(t, ending, data), dir)
		if left, err := os.ReadDir(outside); err != nil || len(left) != 1 {
			t.Errorf("outside the folder: %v, %v", left, err)
		}
	})
}

// TestUnpackSparse checks a tar whose file has holes, as tar -S writes it.
func TestUnpackSparse(t *testing.T) {
	src := t.TempDir()
	f, err := os.Create(filepath.Join(src, "app"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(program); err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(4 << 20); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "download.tar.gz")
	if out, err := exec.CommandContext(t.Context(), "tar", "-cSzf", path, "-C", src, "app").CombinedOutput(); err != nil {
		t.Skipf("no tar that writes sparse files: %v %s", err, out)
	}
	if err := Unpack(t.Context(), tools, path, t.TempDir()); err != nil {
		t.Errorf("Unpack() = %v", err)
	}
}
