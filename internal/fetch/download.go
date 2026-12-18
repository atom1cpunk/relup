package fetch

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// A SpaceError reports too little free space for a download.
type SpaceError struct {
	Dir        string
	Need, Free uint64 // bytes
}

func (e *SpaceError) Error() string {
	return fmt.Sprintf("not enough free space in %s: %s needed, %s free", e.Dir, sizeText(e.Need), sizeText(e.Free))
}

func sizeText(n uint64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GiB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	default:
		return fmt.Sprintf("%d bytes", n)
	}
}

// FreeSpace returns the bytes a user may still write in dir's file system.
func FreeSpace(dir string) (uint64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0, fmt.Errorf("free space in %s: %w", dir, err)
	}
	return freeBytes(st), nil
}

// freeBytes is the room st reports for the user: its block counts are in
// fragment-size units (statvfs(3)), the block size only where the system
// gives no fragment size.
func freeBytes(st syscall.Statfs_t) uint64 {
	unit := st.Frsize
	if unit <= 0 {
		unit = st.Bsize
	}
	return st.Bavail * uint64(unit) //nolint:gosec // G115: a size is never negative
}

// DownloadFile downloads the release file at path in GitHub's API (by its
// ID: "/repositories/<id>/releases/assets/<id>") into a new file called
// name in dir (a name relup chose, 15.1: no folders in it), readable only
// by the user. size is the size GitHub's API declared: there must be room
// for it before the download starts, and a download that turns out larger
// or smaller fails (15.5). The request goes to the API host, with the
// token, and may redirect only to a download host, which never gets it. A
// failed download leaves no file. An answer that isn't a success is a
// *StatusError: what it means (a rate limit, a rejected token) is for the
// caller, and only if the API gave it (StatusError.API).
func (c *Client) DownloadFile(ctx context.Context, path string, size int64, dir, name string) (err error) {
	if name == "" || name == "." || name == ".." || strings.ContainsRune(name, '/') {
		return fmt.Errorf("a download's file name %q isn't a plain name", name)
	}
	u, err := c.downloadURL(path, size)
	if err != nil {
		return err
	}
	free, err := FreeSpace(dir)
	if err != nil {
		return err
	}
	need := uint64(size) //nolint:gosec // G115: downloadURL refused a negative size
	if need > free {
		return &SpaceError{dir, need, free}
	}

	file := filepath.Join(dir, name)
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // G304: a plain name relup chose, in its own temp folder
	if err != nil {
		return fmt.Errorf("saving a download: %w", err)
	}
	defer func() {
		if cerr := f.Close(); err == nil && cerr != nil {
			err = fmt.Errorf("saving a download: %w", cerr)
		}
		if err != nil {
			_ = os.Remove(file)
		}
	}()
	return c.download(ctx, u, size, f)
}

// DownloadSmall downloads a small release file at path, such as a checksum
// list or a signature, into memory, by the same rules as DownloadFile. A
// declared size over the limit for small files (15.5) fails with
// ErrTooLarge before anything is downloaded.
func (c *Client) DownloadSmall(ctx context.Context, path string, size int64) ([]byte, error) {
	u, err := c.downloadURL(path, size)
	if err != nil {
		return nil, err
	}
	if size > c.maxSmallSize {
		return nil, fmt.Errorf("downloading %s: %d bytes declared, at most %d for a checksum list or signature: %w", redact(u), size, c.maxSmallSize, ErrTooLarge)
	}
	var buf bytes.Buffer
	if err := c.download(ctx, u, size, &buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// downloadURL returns a release file's API path as a link, after checking
// it and its declared size.
func (c *Client) downloadURL(path string, size int64) (*url.URL, error) {
	if size < 0 {
		return nil, fmt.Errorf("a download's size %d", size)
	}
	if !strings.HasPrefix(path, "/") {
		return nil, fmt.Errorf("a download's API path must start with /: %q", path)
	}
	u, err := url.Parse("https://" + c.hosts.API + path)
	if err != nil {
		return nil, fmt.Errorf("a download's API path %q: %v", path, err)
	}
	return u, nil
}

// download writes exactly size bytes from the file at u to w: more or
// fewer fail.
func (c *Client) download(ctx context.Context, u *url.URL, size int64, w io.Writer) error {
	h := http.Header{}
	h.Set("Accept", "application/octet-stream") // the file, not its details
	h.Set("X-GitHub-Api-Version", apiVersion)
	resp, err := c.get(ctx, c.downloadRow(), u, h)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return &StatusError{
			URL: redact(resp.Request.URL), Status: resp.StatusCode, Header: resp.Header,
			API: resp.Request.URL.Host == c.hosts.API,
		}
	}
	if resp.ContentLength > size {
		return fmt.Errorf("downloading %s: %d bytes, %d declared: %w", redact(u), resp.ContentLength, size, ErrLargerThanDeclared)
	}
	n, err := io.Copy(w, io.LimitReader(resp.Body, size+1))
	if err != nil {
		return fmt.Errorf("downloading %s: %w", redact(u), err)
	}
	switch {
	case n > size:
		return fmt.Errorf("downloading %s: more than the %d bytes declared: %w", redact(u), size, ErrLargerThanDeclared)
	case n < size:
		return fmt.Errorf("downloading %s: %d of %d bytes: %w", redact(u), n, size, errShort)
	}
	return nil
}

var errShort = errors.New("the download ended early")
