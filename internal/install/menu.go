package install

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"image/png"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/atom1cpunk/relup/internal/safetext"
	"github.com/atom1cpunk/relup/internal/store"
)

// A Menu is what a program's menu entry is made from.
type Menu struct {
	Name       string // "" for the command's name, capitalised
	Icon       []byte // a picture; nil for none
	IconExt    string // ".png" or ".svg"
	MimeTypes  []string
	Categories []string
	// WindowClass is what the program calls its windows, so the desktop
	// shows them under this entry.
	WindowClass string
}

// Limits for what's read from an archive for a menu entry.
const (
	maxDesktopFile = 256 << 10
	maxIcon        = 8 << 20
)

// LookMenu finds what a menu entry needs in an unpacked archive, whose
// program is program ("" for an AppImage, which has only one). ok is false when it doesn't look like a graphical
// program: it has no menu entry of its own for the program, and no icons
// next to a program that needs its folder.
func LookMenu(folder fs.FS, program string, alone bool) (m Menu, ok bool, err error) {
	files, err := listFiles(folder)
	if err != nil {
		return Menu{}, false, err
	}
	entry, err := desktopEntry(folder, files, program)
	if err != nil {
		return Menu{}, false, err
	}
	if entry["Terminal"] == "true" || entry["NoDisplay"] == "true" {
		return Menu{}, false, nil
	}
	m.Icon, m.IconExt, err = icon(folder, files, entry["Icon"], path.Base(program))
	if err != nil {
		return Menu{}, false, err
	}
	if entry == nil {
		return m, !alone && m.Icon != nil, nil
	}
	m.Name = safetext.Line(entry["Name"])
	m.MimeTypes = matching(entry["MimeType"], mimeType)
	m.Categories = matching(entry["Categories"], word)
	if word.MatchString(entry["StartupWMClass"]) {
		m.WindowClass = entry["StartupWMClass"]
	}
	return m, true, nil
}

// The values taken from a program's own entry: anything else is left out.
var (
	mimeType = regexp.MustCompile(`^[A-Za-z0-9.+-]+/[A-Za-z0-9.+_-]+$`)
	word     = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
)

// matching returns the items of a desktop entry's list that match re.
func matching(list string, re *regexp.Regexp) []string {
	return slices.DeleteFunc(strings.Split(list, ";"), func(s string) bool { return !re.MatchString(s) })
}

// desktopEntry returns the keys of the archive's menu entry for program:
// the one that starts it, or else the only one there is; nil for none. With
// no program ("", an AppImage), it's the one nearest the top. A hidden one,
// often a helper's, counts only when there's no other.
func desktopEntry(folder fs.FS, files []string, program string) (map[string]string, error) {
	var entries, hidden []map[string]string
	for _, name := range files {
		if path.Ext(name) != ".desktop" {
			continue
		}
		data, err := readSmall(folder, name, maxDesktopFile)
		if err != nil {
			return nil, err
		}
		entry := parseDesktop(string(data))
		if entry["Type"] != "Application" {
			continue
		}
		if entry["NoDisplay"] == "true" {
			hidden = append(hidden, entry)
			continue
		}
		if fields := strings.Fields(entry["Exec"]); len(fields) > 0 && path.Base(strings.Trim(fields[0], `"`)) == path.Base(program) {
			return entry, nil
		}
		if program == "" {
			return entry, nil
		}
		entries = append(entries, entry)
	}
	if len(entries) == 1 {
		return entries[0], nil
	}
	if len(entries) == 0 && len(hidden) > 0 {
		return hidden[0], nil
	}
	return nil, nil
}

// parseDesktop reads the main group of a desktop entry file.
func parseDesktop(text string) map[string]string {
	entry := map[string]string{}
	in := false
	for line := range strings.Lines(text) {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			in = line == "[Desktop Entry]"
			continue
		}
		if key, value, ok := strings.Cut(line, "="); ok && in {
			entry[strings.TrimSpace(key)] = strings.TrimSpace(value)
		}
	}
	return entry
}

// readSmall reads a file, nil when it's larger than limit.
func readSmall(folder fs.FS, name string, limit int64) ([]byte, error) {
	f, err := folder.Open(name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if int64(len(data)) > limit {
		return nil, err
	}
	return data, err
}

// icon returns the best picture for the program: one with the name its menu
// entry gives; else one named after the program or in a folder for icons.
// An SVG is best, then the largest PNG.
func icon(folder fs.FS, files []string, wanted, program string) (data []byte, ext string, err error) {
	wanted = strings.TrimSuffix(strings.TrimSuffix(path.Base(wanted), ".png"), ".svg")
	best, bestRank := "", [2]int{}
	for _, name := range files {
		ext := strings.ToLower(path.Ext(name))
		if ext != ".png" && ext != ".svg" {
			continue
		}
		rank := [2]int{}
		base := strings.TrimSuffix(path.Base(name), path.Ext(name))
		switch {
		case base == wanted:
			rank[0] = 3
		case strings.EqualFold(base, program):
			rank[0] = 2
		case inIconFolder(name):
			rank[0] = 1
		default:
			continue
		}
		data, err := readSmall(folder, name, maxIcon)
		if err != nil {
			return nil, "", err
		}
		if ext == ".svg" {
			rank[1] = 1 << 20
		} else if c, err := png.DecodeConfig(bytes.NewReader(data)); err == nil {
			rank[1] = c.Width
		}
		if rank[1] > 0 && len(data) > 0 && slices.Compare(rank[:], bestRank[:]) > 0 {
			best, bestRank = name, rank
		}
	}
	if best == "" {
		return nil, "", nil
	}
	data, err = readSmall(folder, best, maxIcon)
	return data, strings.ToLower(path.Ext(best)), err
}

func inIconFolder(name string) bool {
	for d := range strings.SplitSeq(strings.ToLower(path.Dir(name)), "/") {
		if d == "icon" || d == "icons" || d == "pixmaps" {
			return true
		}
	}
	return false
}

// ErrMenuTaken reports a menu entry that relup didn't write under the name
// it would use.
var ErrMenuTaken = errors.New("there is a menu entry with this name already")

func entryPath(d store.Dirs, tool, name string) string {
	return filepath.Join(d.DataHome, "applications", tool+"-"+name+".desktop")
}

// CheckMenu returns ErrMenuTaken when the menu entry for the program called
// name, started by command, would replace one that isn't relup's. One that
// starts the same command is relup's: from before the program was removed
// from its list.
func CheckMenu(d store.Dirs, tool, name, command string) error {
	path := entryPath(d, tool, name)
	text, err := os.ReadFile(path) //nolint:gosec // G304: a menu entry by relup's own naming
	if errors.Is(err, fs.ErrNotExist) || strings.Contains(string(text), "\nExec="+escape(quoteExec(command))) {
		return nil
	}
	return fmt.Errorf("%w: %s", ErrMenuTaken, path)
}

// PlaceMenu writes the menu entry of the program called name, which command
// starts, and its icon; before is what relup wrote for it earlier, which it
// replaces. tool is relup's own name.
func PlaceMenu(d store.Dirs, log *store.Log, tool, name, command string, m Menu, before store.MenuEntry) (store.MenuEntry, error) {
	fail := func(err error) (store.MenuEntry, error) {
		return before, fmt.Errorf("adding %s to the menu: %w", name, err)
	}
	now := store.MenuEntry{Path: entryPath(d, tool, name)}
	if before.Path != now.Path {
		if err := CheckMenu(d, tool, name, command); err != nil {
			return fail(err)
		}
	}
	if m.Icon != nil {
		now.Icon = filepath.Join(d.Data, "icons", name+m.IconExt)
		if err := store.MkdirPrivate(filepath.Dir(now.Icon)); err != nil {
			return fail(err)
		}
		if err := writeLogged(log, "icon", now.Icon, m.Icon); err != nil {
			return fail(err)
		}
	}
	if err := store.MkdirPrivate(filepath.Dir(now.Path)); err != nil {
		return fail(err)
	}
	if err := writeLogged(log, "menu entry", now.Path, []byte(entryText(name, command, now.Icon, m))); err != nil {
		return fail(err)
	}
	if before.Icon != "" && before.Icon != now.Icon {
		// An icon nothing uses any more.
		_ = log.Change("delete", "icon "+before.Icon, func() error { return os.Remove(before.Icon) })
	}
	return now, nil
}

// RenameMenu moves the menu entry e, which starts the command was, to the
// program's new name and command, with its icon. tool is relup's own name.
// The rest of the entry stays as it is.
func RenameMenu(d store.Dirs, log *store.Log, tool, name, was, command string, e store.MenuEntry) (store.MenuEntry, error) {
	fail := func(err error) (store.MenuEntry, error) {
		return e, fmt.Errorf("renaming the menu entry %s: %w", e.Path, err)
	}
	if err := CheckMenu(d, tool, name, command); err != nil {
		return fail(err)
	}
	now := store.MenuEntry{Path: entryPath(d, tool, name)}
	text, err := os.ReadFile(e.Path)
	if err != nil {
		return fail(err)
	}
	entry := strings.Replace(string(text), "\nExec="+escape(quoteExec(was)), "\nExec="+escape(quoteExec(command)), 1)
	if e.Icon != "" {
		now.Icon = filepath.Join(d.Data, "icons", name+filepath.Ext(e.Icon))
		icon, err := os.ReadFile(e.Icon)
		if err != nil {
			return fail(err)
		}
		if err := writeLogged(log, "icon", now.Icon, icon); err != nil {
			return fail(err)
		}
		entry = strings.Replace(entry, "\nIcon="+escape(e.Icon)+"\n", "\nIcon="+escape(now.Icon)+"\n", 1)
	}
	if err := writeLogged(log, "menu entry", now.Path, []byte(entry)); err != nil {
		return fail(err)
	}
	return now, RemoveMenu(d, log, e)
}

// writeLogged writes a file; what says what it is, for the log.
func writeLogged(log *store.Log, what, path string, data []byte) error {
	return log.Change(putting(path), what+" "+path, func() error { return store.WriteFile(path, data) })
}

// RemoveMenu removes the menu entry and icon relup wrote; those that are gone
// already are no error.
func RemoveMenu(d store.Dirs, log *store.Log, e store.MenuEntry) error {
	for _, f := range []struct{ what, path, folder string }{
		{"menu entry", e.Path, filepath.Join(d.DataHome, "applications")},
		{"icon", e.Icon, filepath.Join(d.Data, "icons")},
	} {
		if f.path == "" {
			continue
		}
		if filepath.Dir(f.path) != f.folder {
			return fmt.Errorf("removing %s: it isn't in %s", f.path, f.folder)
		}
		if err := log.Change("delete", f.what+" "+f.path, func() error { return os.Remove(f.path) }); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// entryText returns a desktop entry file.
func entryText(name, command, icon string, m Menu) string {
	var b strings.Builder
	line := func(key, value string) {
		if value != "" {
			b.WriteString(key + "=" + escape(value) + "\n")
		}
	}
	b.WriteString("[Desktop Entry]\n")
	line("Type", "Application")
	line("Name", cmp.Or(m.Name, strings.ToUpper(name[:1])+name[1:]))
	exec := quoteExec(command)
	switch {
	case slices.ContainsFunc(m.MimeTypes, func(s string) bool { return strings.HasPrefix(s, "x-scheme-handler/") }):
		exec += " %U"
	case len(m.MimeTypes) > 0:
		exec += " %F"
	}
	line("Exec", exec)
	line("Icon", icon)
	line("Terminal", "false")
	if len(m.MimeTypes) > 0 {
		line("MimeType", strings.Join(m.MimeTypes, ";")+";")
	}
	if len(m.Categories) > 0 {
		line("Categories", strings.Join(m.Categories, ";")+";")
	}
	line("StartupWMClass", m.WindowClass)
	return b.String()
}

// escape writes a value as desktop entry files want it.
func escape(value string) string { return strings.ReplaceAll(value, `\`, `\\`) }

// quoteExec quotes a path for a desktop entry's Exec key, where % starts a
// placeholder.
func quoteExec(path string) string {
	path = strings.ReplaceAll(path, "%", "%%")
	quoted := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "`", "\\`", "$", `\$`).Replace(path)
	return `"` + quoted + `"`
}
