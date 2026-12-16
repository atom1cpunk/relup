package store

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// maxTokenSize is the largest token file relup reads.
const maxTokenSize = 4096

// A TokenFileError reports a token file relup won't use for this run
// (GO-PLAN.md, 3a). Problem says what's wrong and Fix how to put it right;
// neither includes the token.
type TokenFileError struct {
	Path, Problem, Fix string
}

func (e *TokenFileError) Error() string {
	if e.Fix == "" {
		return fmt.Sprintf("the token file %s %s", e.Path, e.Problem)
	}
	return fmt.Sprintf("the token file %s %s; %s", e.Path, e.Problem, e.Fix)
}

// ReadToken returns the GitHub token saved at path. The file is opened
// without following links and checked on the opened file: a regular file,
// the user's, readable by no one else (3a); otherwise a *TokenFileError. An
// error wrapping os.ErrNotExist means there is no token file.
func ReadToken(path string) (string, error) {
	// O_NONBLOCK: a pipe put in its place can't make open wait.
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0) //nolint:gosec // G304: relup's own token file
	if errors.Is(err, syscall.ELOOP) {
		return "", &TokenFileError{path, "is a symbolic link", "save the token again"}
	}
	if err != nil {
		return "", fmt.Errorf("reading the token: %w", err)
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return "", fmt.Errorf("reading the token: %w", err)
	}
	if !info.Mode().IsRegular() {
		return "", &TokenFileError{path, "isn't a regular file", "save the token again"}
	}
	if st, ok := info.Sys().(*syscall.Stat_t); ok && int(st.Uid) != os.Getuid() {
		return "", &TokenFileError{path, "belongs to another user", "save the token again"}
	}
	if perm := info.Mode().Perm(); perm&0o077 != 0 {
		return "", &TokenFileError{path, fmt.Sprintf("can be read by others (mode %04o)", perm), "run: chmod 600 " + path}
	}
	data, err := io.ReadAll(io.LimitReader(f, maxTokenSize+1))
	if err != nil {
		return "", fmt.Errorf("reading the token: %w", err)
	}
	if len(data) > maxTokenSize {
		return "", &TokenFileError{path, "is too large to be a token", "save the token again"}
	}
	token := strings.TrimSpace(string(data))
	if err := checkToken(token); err != nil {
		return "", &TokenFileError{path, "holds " + err.Error(), "save the token again"}
	}
	return token, nil
}

// SaveToken saves token at path, readable only by the user, creating its
// folder if needed.
func SaveToken(path, token string) error {
	if err := checkToken(token); err != nil {
		return fmt.Errorf("not saved: %w", err)
	}
	if err := MkdirPrivate(filepath.Dir(path)); err != nil {
		return err
	}
	return WriteFile(path, []byte(token+"\n"))
}

// RemoveToken removes the token file at path. removed is false when there
// was none, which is no error.
func RemoveToken(path string) (removed bool, err error) {
	err = os.Remove(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("removing the token: %w", err)
	}
	return true, nil
}

// checkToken reports whether token can be one: printable ASCII without
// spaces, as GitHub's are, so it can never break the request it's sent in,
// and short enough for ReadToken to read back with its line end.
func checkToken(token string) error {
	if token == "" {
		return errors.New("no token")
	}
	if len(token) >= maxTokenSize {
		return errors.New("something too long to be a token")
	}
	for i := range len(token) {
		if c := token[i]; c <= ' ' || c > '~' {
			return errors.New("something that isn't a token (spaces or other characters)")
		}
	}
	return nil
}
