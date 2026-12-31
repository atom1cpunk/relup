package install

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestDecompress(t *testing.T) {
	const want = "#!/bin/sh\necho packed\n"
	bz2, err := os.ReadFile("testdata/program.bz2")
	if err != nil {
		t.Fatal(err)
	}
	var gz bytes.Buffer
	z := gzip.NewWriter(&gz)
	_, _ = z.Write([]byte(want))
	_ = z.Close()
	for _, tt := range []struct {
		name string
		data []byte
		ok   bool
	}{
		{"download.bz2", bz2, true},
		{"download.gz", gz.Bytes(), true},
		{"download.gz", gz.Bytes()[:gz.Len()-6], false},
		{"download.gz", []byte("<html>"), false},
		{"download.bz2", []byte("<html>"), false},
		{"download.xz", bz2, false},
	} {
		dir := t.TempDir()
		path, to := filepath.Join(dir, tt.name), filepath.Join(dir, "program")
		if err := os.WriteFile(path, tt.data, 0o600); err != nil {
			t.Fatal(err)
		}
		err := Decompress(t.Context(), path, to)
		if (err == nil) != tt.ok {
			t.Errorf("Decompress(%s, %d bytes) = %v, want ok %v", tt.name, len(tt.data), err, tt.ok)
		}
		if got, _ := os.ReadFile(to); tt.ok && string(got) != want {
			t.Errorf("Decompress(%s) wrote %q, want %q", tt.name, got, want)
		}
	}

	stop := errors.New("stopped")
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(stop)
	if err := Decompress(ctx, "testdata/program.bz2", filepath.Join(t.TempDir(), "program")); !errors.Is(err, stop) {
		t.Errorf("Decompress() after a stop = %v, want the stop's cause", err)
	}
}
