package store

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// A followed program is a program of config.json as the log tells of it.
type followed struct {
	name, product string
	repoID        int64
	choices       [][2]string // what each is, and its value
}

// followedIn returns the programs of c, copied: changing c doesn't change
// them.
func followedIn(c Config) []followed {
	var out []followed
	for _, p := range c.Programs {
		out = append(out, followed{name: p.Name, product: p.Product, repoID: p.RepoID, choices: [][2]string{
			{"repository", p.Owner + "/" + p.Repo},
			{"product", p.Product},
			{"file", p.FilePattern},
			{"command", p.CommandName()},
			{"program in the archive", cmp.Or(p.InsidePath, p.Inside)},
			{"pre-releases", strconv.FormatBool(p.Prereleases)},
			{"single file", strconv.FormatBool(p.SingleFile)},
			{"only report new versions", strconv.FormatBool(p.ReportOnly)},
			{"install over its own updates", strconv.FormatBool(p.KeepInstalling)},
			{"menu entry", p.Menu},
			{"pinned", p.Pinned},
			{"skipped", strings.Join(p.Skipped, ", ")},
		}})
	}
	return out
}

// logChoices writes what changed between two versions of config.json. What
// came of adding a program is add's to say.
func (l *Log) logChoices(before, after []followed) {
	var known []string // the names in before that after has, or has renamed
	for _, now := range after {
		i := slices.IndexFunc(before, func(f followed) bool { return f.name == now.name })
		if i < 0 {
			i = slices.IndexFunc(before, func(f followed) bool {
				return f.repoID == now.repoID && f.product == now.product && !slices.ContainsFunc(after, func(a followed) bool { return a.name == f.name })
			})
		}
		if i < 0 {
			l.For(now.name).Debugf("added, from %s (GitHub ID %d), file %s", now.choices[0][1], now.repoID, cmp.Or(now.choices[2][1], "none yet"))
			continue
		}
		was := before[i]
		known = append(known, was.name)
		if was.name != now.name {
			l.For(was.name).Called(now.name)
		}
		for j, c := range now.choices {
			if old := was.choices[j][1]; old != c[1] {
				l.For(now.name).Printf("%s: %s → %s", c[0], cmp.Or(old, "none"), cmp.Or(c[1], "none"))
			}
		}
	}
	for _, was := range before {
		if !slices.Contains(known, was.name) {
			l.For(was.name).Printf("not tracked any more")
		}
	}
}

// damagedNote is what the log says of a damaged file that was replaced.
func damagedNote(path string) string { return fmt.Sprintf("%s (damaged) to %s", path, damaged(path)) }
