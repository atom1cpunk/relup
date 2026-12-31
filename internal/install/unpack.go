// Package install puts programs that aren't packages in place, and removes
// them: single files, archives and their menu entries (GO-PLAN.md §3.5).
package install

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"compress/bzip2"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/klauspost/compress/zstd"

	"github.com/atom1cpunk/relup/internal/system"
)

// Modes of what's unpacked and installed. An archive's own modes count only
// for whether a file can be run.
const (
	dirMode     = 0o755
	fileMode    = 0o644
	programMode = 0o755
)

// maxLink is the longest symbolic link target read from a zip archive.
const maxLink = 4096

// Unpack unpacks the archive at path into the folder dir, which must exist;
// the ending of path says what kind it is. Nothing is written outside dir:
// an archive with a name that leads outside it, directly or through a link
// it made, fails. So does one with anything but files, folders and links.
// After an error dir holds what was unpacked so far. A stop (ctx canceled)
// ends it with the stop's cause. A .tar.xz needs the system's xz, from tools:
// it's three times as fast as the Go library, which can't read every kind.
func Unpack(ctx context.Context, tools *system.Tools, path, dir string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return fmt.Errorf("unpacking: %w", err)
	}
	defer func() { _ = root.Close() }()
	f, err := os.Open(path) //nolint:gosec // G304: a path relup chose
	if err != nil {
		return fmt.Errorf("unpacking: %w", err)
	}
	defer func() { _ = f.Close() }()
	src := stoppable{ctx, f}
	switch {
	case strings.HasSuffix(path, ".zip"):
		err = unzip(src, root)
	case strings.HasSuffix(path, ".tar.xz"), strings.HasSuffix(path, ".txz"):
		err = tools.Filter(ctx, "xz", []string{"--decompress", "--stdout"}, f, func(r io.Reader) error { return untar(r, root) })
	default:
		err = untarFile(src, path, root)
	}
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	if err != nil {
		return fmt.Errorf("unpacking: %w", err)
	}
	return nil
}

// Decompress writes the compressed program at path, a .gz or .bz2, to the new
// file to. A stop (ctx canceled) ends it with the stop's cause.
func Decompress(ctx context.Context, path, to string) (err error) {
	defer func() {
		if ctx.Err() != nil {
			err = context.Cause(ctx)
		} else if err != nil {
			err = fmt.Errorf("unpacking: %w", err)
		}
	}()
	f, err := os.Open(path) //nolint:gosec // G304: a path relup chose
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	var r io.Reader
	in := bufio.NewReaderSize(stoppable{ctx, f}, 1<<20)
	switch filepath.Ext(path) {
	case ".gz":
		if r, err = gzip.NewReader(in); err != nil {
			return err
		}
	case ".bz2":
		r = bzip2.NewReader(in)
	default:
		return fmt.Errorf("%s isn't a compressed file relup unpacks", filepath.Base(path))
	}
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // G304: a path relup chose
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, out.Close()) }()
	_, err = io.Copy(out, r) //nolint:gosec // G110: as large as the program is, like any archive's
	return err
}

// stoppable is a file whose reads fail once ctx is canceled.
type stoppable struct {
	ctx context.Context //nolint:containedctx // io.Reader has no other way to be stopped; it lives as long as one Unpack call
	f   *os.File
}

func (s stoppable) Read(p []byte) (int, error) {
	if s.ctx.Err() != nil {
		return 0, context.Cause(s.ctx)
	}
	return s.f.Read(p)
}

func (s stoppable) ReadAt(p []byte, off int64) (int, error) {
	if s.ctx.Err() != nil {
		return 0, context.Cause(s.ctx)
	}
	return s.f.ReadAt(p, off)
}

// untarFile unpacks a tar archive, compressed as path's ending says.
func untarFile(src io.Reader, path string, root *os.Root) error {
	in := bufio.NewReaderSize(src, 1<<20)
	hasEnding := func(endings ...string) bool {
		for _, e := range endings {
			if strings.HasSuffix(path, e) {
				return true
			}
		}
		return false
	}
	switch {
	case hasEnding(".tar"):
		return untar(in, root)
	case hasEnding(".tar.gz", ".tgz"):
		r, err := gzip.NewReader(in)
		if err != nil {
			return err
		}
		return untar(r, root)
	case hasEnding(".tar.bz2", ".tbz2"):
		return untar(bzip2.NewReader(in), root)
	case hasEnding(".tar.zst", ".tzst"):
		r, err := zstd.NewReader(in, zstd.WithDecoderConcurrency(1))
		if err != nil {
			return err
		}
		defer r.Close()
		return untar(r, root)
	}
	return fmt.Errorf("%s isn't an archive relup unpacks", filepath.Base(path))
}

func untar(r io.Reader, root *os.Root) error {
	tr := tar.NewReader(r)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		switch h.Typeflag {
		case tar.TypeXGlobalHeader: // comments, such as git's commit ID
			continue
		case tar.TypeDir:
			err = makeDir(root, h.Name)
		case tar.TypeReg, tar.TypeGNUSparse:
			err = writeFile(root, h.Name, tr, h.FileInfo().Mode())
		case tar.TypeSymlink:
			err = makeLink(root, h.Name, func(name string) error { return root.Symlink(h.Linkname, name) })
		case tar.TypeLink:
			err = makeLink(root, h.Name, func(name string) error { return root.Link(filepath.Clean(h.Linkname), name) })
		default:
			err = fmt.Errorf("%q isn't a file, a folder or a link", h.Name)
		}
		if err != nil {
			return err
		}
	}
}

func unzip(src stoppable, root *os.Root) error {
	info, err := src.f.Stat()
	if err != nil {
		return err
	}
	zr, err := zip.NewReader(src, info.Size())
	if err != nil {
		return err
	}
	for _, f := range zr.File {
		if err := unzipOne(f, root); err != nil {
			return err
		}
	}
	return nil
}

func unzipOne(f *zip.File, root *os.Root) error {
	mode := f.Mode()
	if mode.IsDir() {
		return makeDir(root, f.Name)
	}
	if !mode.IsRegular() && mode.Type() != fs.ModeSymlink {
		return fmt.Errorf("%q isn't a file, a folder or a link", f.Name)
	}
	r, err := f.Open()
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	if mode.IsRegular() {
		return writeFile(root, f.Name, r, mode)
	}
	target, err := io.ReadAll(io.LimitReader(r, maxLink+1))
	if err != nil {
		return err
	}
	if len(target) > maxLink {
		return fmt.Errorf("the link %q is longer than %d bytes", f.Name, maxLink)
	}
	return makeLink(root, f.Name, func(name string) error { return root.Symlink(string(target), name) })
}

// localName returns an archive's name for a file as a path inside the
// folder it's unpacked in.
func localName(name string) (string, error) {
	if !filepath.IsLocal(name) {
		return "", fmt.Errorf("%q leads outside the archive's folder", name)
	}
	return filepath.Clean(name), nil
}

func makeDir(root *os.Root, name string) error {
	name, err := localName(name)
	if err != nil {
		return err
	}
	return root.MkdirAll(name, dirMode)
}

// writeFile writes the file name from r. A name that comes twice in an
// archive is the later file's.
func writeFile(root *os.Root, name string, r io.Reader, mode fs.FileMode) (err error) {
	name, err = replace(root, name)
	if err != nil {
		return err
	}
	perm := fs.FileMode(fileMode)
	if mode&0o111 != 0 {
		perm = programMode
	}
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	_, err = io.Copy(f, r)
	return err
}

func makeLink(root *os.Root, name string, link func(name string) error) error {
	name, err := replace(root, name)
	if err != nil {
		return err
	}
	return link(name)
}

// replace makes room for name: its folder exists, and nothing has the name.
func replace(root *os.Root, name string) (string, error) {
	name, err := localName(name)
	if err != nil {
		return "", err
	}
	if err := root.MkdirAll(filepath.Dir(name), dirMode); err != nil {
		return "", err
	}
	if err := root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	return name, nil
}
