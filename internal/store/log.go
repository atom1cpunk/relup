package store

import (
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/atom1cpunk/relup/internal/safetext"
)

// maxLogSize is the size at which the log starts again in a new file.
const maxLogSize = 1 << 20

// A Log writes what one action does to relup's log (GO-PLAN.md §3.1): what
// the user asked, each change before and after it's made, and how it ended.
// Every line has the action's number, since several runs may write at once.
// relup never decides anything by it. A nil *Log writes nothing.
type Log struct {
	file    *logFile
	program string // the program its lines are about; "" for none
}

// logFile is what the Logs of one action share.
type logFile struct {
	path   string
	number int
	debug  bool
	now    func() time.Time
	warn   func(error)
	home   *regexp.Regexp // the user's home folder at the start of a path

	mu     sync.Mutex
	hidden []string
	failed string // the last failure logged
	warned bool
}

// NewLog returns the log of a new action. debug adds the lines of Debugf.
// home is the user's home folder, shown as "~". When the log can't be
// written, warn is called, once, and the action goes on.
func NewLog(d Dirs, home string, debug bool, now func() time.Time, warn func(error)) *Log {
	f := &logFile{
		path: d.LogFile(), number: 1000 + rand.IntN(9000), debug: debug, now: now, warn: warn, //nolint:gosec // G404: only tells actions apart
		home: homePath(home),
	}
	err := MkdirPrivate(filepath.Dir(f.path))
	if err == nil {
		err = rotate(f.path)
	}
	f.check(err)
	return &Log{file: f}
}

// homePath matches the user's home folder at the start of a path in a text,
// and inHome is what replaces it.
func homePath(home string) *regexp.Regexp {
	return regexp.MustCompile(`(^|[^\w./-])` + regexp.QuoteMeta(filepath.Clean(home)) + `/`)
}

const inHome = "$1~/"

// ShortPaths returns text with the user's home folder shown as "~", as the
// log shows it.
func ShortPaths(text, home string) string { return homePath(home).ReplaceAllString(text, inHome) }

// rotate renames a full log, replacing the one renamed before. The file lock
// keeps two runs from both doing it, which would lose the full one.
func rotate(path string) error {
	f, err := os.Open(path) //nolint:gosec // G304: relup's own log
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil { //nolint:gosec // G115: a file descriptor fits in an int
		return err
	}
	opened, err := f.Stat()
	if err != nil || opened.Size() < maxLogSize {
		return err
	}
	if now, err := os.Stat(path); err != nil || !os.SameFile(now, opened) {
		return nil // another run did it
	}
	return os.Rename(path, path+".1")
}

// For returns the log for lines about the program called name.
func (l *Log) For(name string) *Log {
	if l == nil {
		return nil
	}
	return &Log{file: l.file, program: name}
}

// Hide keeps secret out of every line from now on.
func (l *Log) Hide(secret string) {
	if l == nil || secret == "" {
		return
	}
	l.file.mu.Lock()
	defer l.file.mu.Unlock()
	quoted := strconv.Quote(secret) // as an error's %q writes it
	for _, s := range []string{secret, quoted[1 : len(quoted)-1]} {
		l.file.hidden = append(l.file.hidden, safetext.Line(s))
	}
}

// Printf writes a line.
func (l *Log) Printf(format string, args ...any) {
	if l == nil {
		return
	}
	text := fmt.Sprintf(format, args...)
	if l.program != "" {
		text = l.program + ": " + text
	}
	l.file.write(text)
}

// Debugf writes a line when the action runs with --debug.
func (l *Log) Debugf(format string, args ...any) {
	if l != nil && l.file.debug {
		l.Printf(format, args...)
	}
}

// Failed writes that what was being done failed with err.
func (l *Log) Failed(doing string, err error) {
	if l == nil {
		return
	}
	l.Printf("%s failed: %v", doing, err)
	l.file.mu.Lock()
	defer l.file.mu.Unlock()
	l.file.failed = safetext.Line(err.Error())
}

// told starts the line of an error the user saw.
const told = "told you: "

// Told writes the error message a front end showed, unless it only repeats
// the last one Failed wrote.
func (l *Log) Told(message string) {
	if l == nil {
		return
	}
	l.file.mu.Lock()
	repeated := l.file.failed != "" && strings.Contains(safetext.Line(message), l.file.failed)
	l.file.mu.Unlock()
	if !repeated {
		l.Printf("%s%s", told, message)
	}
}

// Change makes a change on disk, with a line before it and one after it, so
// the log shows where a crash came. verb ends with an e: "create",
// "replace", "rename" or "delete".
func (l *Log) Change(verb, what string, change func() error) error {
	stem := strings.TrimSuffix(verb, "e")
	l.Printf("%sing %s", stem, what)
	err := change()
	switch {
	case err == nil:
		l.Printf("%sed %s", stem, what)
	case verb == "delete" && errors.Is(err, fs.ErrNotExist):
		l.Printf("%s was gone already", what)
	default:
		l.Failed(stem+"ing "+what, err)
	}
	return err
}

// What a secret looks like when nobody said it's one: GitHub's tokens, a
// link's user name and password, and what follows its "?".
var (
	tokenLike = regexp.MustCompile(`\b(gh[oprsu]_|github_pat_)[A-Za-z0-9_]{10,}`)
	linkUser  = regexp.MustCompile(`://[^\s/]*@`)
	linkQuery = regexp.MustCompile(`(://[^\s?]*)\?\S*`)
)

func (f *logFile) write(text string) {
	f.mu.Lock()
	text = safetext.Line(text)
	for _, s := range f.hidden {
		text = strings.ReplaceAll(text, s, "(hidden)")
	}
	text = tokenLike.ReplaceAllString(text, "(hidden)")
	text = linkUser.ReplaceAllString(text, "://")
	text = linkQuery.ReplaceAllString(text, "$1")
	text = f.home.ReplaceAllString(text, inHome)
	err := appendLine(f.path, fmt.Sprintf("%s [%d] %s\n", f.now().Format(time.DateTime), f.number, text))
	f.mu.Unlock()
	f.check(err)
}

// appendLine opens the file for one line only: another run may have renamed
// it since the last one.
func appendLine(path, line string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, fileMode) //nolint:gosec // G304: relup's own log
	if err != nil {
		return err
	}
	_, err = f.WriteString(line)
	return errors.Join(err, f.Close())
}

func (f *logFile) check(err error) {
	if err == nil {
		return
	}
	f.mu.Lock()
	first := !f.warned
	f.warned = true
	f.mu.Unlock()
	if first {
		f.warn(fmt.Errorf("the log can't be written: %w", err))
	}
}

// Written reports whether every line so far was written.
func (l *Log) Written() bool {
	if l == nil {
		return false
	}
	l.file.mu.Lock()
	defer l.file.mu.Unlock()
	return !l.file.warned
}
