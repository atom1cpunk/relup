package store

import (
	"errors"
	"io/fs"
	"regexp"
	"slices"
	"strings"
)

// The texts ReadLog reads an action by.
const (
	asked    = "you ran: "
	finished = "finished, "
	stopped  = "stopped by "
	calledIs = "is called "
	fromNow  = " from now on"
)

// Asked writes the user's request, an action's first line.
func (l *Log) Asked(request string) { l.Printf("%s%s", asked, request) }

// Finished writes how an action ended, its last line. stop is the signal that
// stopped it, "" for none.
func (l *Log) Finished(stop string, code int) {
	start := finished
	if stop != "" {
		start = stopped + stop + ", "
	}
	l.Printf("%sexit %d", start, code)
}

// Called writes that the program has another name from now on.
func (l *Log) Called(name string) { l.Printf("%s%s%s", calledIs, name, fromNow) }

// logLine matches a line of the log: when, the action's number, the text.
var logLine = regexp.MustCompile(`^\S+ \S+ \[(\d+)\] (.*)$`)

// ReadLog returns the log's actions, the oldest first, each as its lines.
// With a program's name, it's every action that did something with it, without
// the lines about others; its earlier names count too.
func ReadLog(d Dirs, program string) ([][]string, error) {
	var lines []string
	for _, path := range []string{d.LogFile() + ".1", d.LogFile()} {
		data, err := readFile(path)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		lines = append(lines, strings.FieldsFunc(string(data), func(r rune) bool { return r == '\n' })...)
	}
	about := aboutProgram(lines, program)

	type action struct {
		lines []string
		about bool
	}
	var actions []*action
	open := map[string]*action{} // by number: a number may come again later
	for i, line := range lines {
		m := logLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		number, text := m[1], m[2]
		first := strings.HasPrefix(text, asked)
		a := open[number]
		if a == nil || first {
			a = &action{}
			open[number], actions = a, append(actions, a)
		}
		last := strings.HasPrefix(text, finished) || strings.HasPrefix(text, stopped)
		if program == "" || about[i] || first || last {
			a.lines = append(a.lines, line)
		}
		a.about = a.about || program == "" || about[i]
	}
	actions = slices.DeleteFunc(actions, func(a *action) bool { return !a.about })
	var out [][]string
	for _, a := range actions {
		out = append(out, a.lines)
	}
	return out, nil
}

// aboutProgram reports which lines are about a program. It reads them from
// the last to the first, so that a program's earlier names are known when
// their lines come.
func aboutProgram(lines []string, program string) []bool {
	about := make([]bool, len(lines))
	names := map[string]bool{program: true}
	for i, line := range slices.Backward(lines) {
		m := logLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		name, rest, _ := strings.Cut(strings.TrimPrefix(m[2], told), ": ")
		if to, ok := strings.CutPrefix(rest, calledIs); ok && names[strings.TrimSuffix(to, fromNow)] {
			names[name] = true
		}
		about[i] = names[name] || talksOf(m[2], names)
	}
	return about
}

// talksOf reports whether a line is a question, an answer or an error the
// user saw, and names one of the programs.
func talksOf(text string, names map[string]bool) bool {
	talk := slices.ContainsFunc([]string{told, "you chose ", "you typed ", "you said ", "you cancelled", "yes, by --yes", "no, with nobody", "nobody to ask"},
		func(start string) bool { return strings.HasPrefix(text, start) })
	return talk && slices.ContainsFunc(strings.FieldsFunc(text, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && !strings.ContainsRune("._+-", r)
	}), func(word string) bool { return names[word] || names[strings.TrimRight(word, ".")] })
}
