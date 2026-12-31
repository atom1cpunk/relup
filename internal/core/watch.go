package core

import (
	"context"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/atom1cpunk/relup/internal/github"
	"github.com/atom1cpunk/relup/internal/store"
)

// WatchAge is how long an answer about a watched project is used again: looking
// at the list often doesn't ask GitHub each time (GO-PLAN.md §3.8).
const WatchAge = time.Hour

// News is what the watch list shows of a project.
type News struct {
	Project store.Watched // with the names it has now
	// Latest is its newest release, by date; its Tag is "" when there's none.
	Latest github.Release
	// New is how many releases came out since the user last looked.
	New int
	// From says how old the answer is, and why it's a saved one.
	From github.From
	// Seen is the project's record once this news was shown.
	Seen store.WatchedState
}

// LookAtProject returns the news of a watched project. st is its record, nil
// when there is none yet: then nothing is news. What was news stays news until
// an answer from at least WatchAge later is shown, whoever asked for the ones
// in between; a saved answer used because GitHub gave none doesn't count.
func LookAtProject(ctx context.Context, s *github.Session, w store.Watched, st *store.WatchedState) (News, error) {
	releases, _, from, err := s.Releases(ctx, w.RepoID, 1)
	if err != nil {
		return News{}, err
	}
	n := News{Project: w, From: from}
	for _, r := range releases {
		if r.Owner != "" {
			n.Project.Owner, n.Project.Repo = r.Owner, r.Repo
			break
		}
	}
	releases = shown(releases, w.Prereleases)
	// Only of those shown: a pre-release keeps its date when it becomes the
	// final release, which is news then.
	var newest time.Time
	for _, r := range releases {
		if r.Published.After(newest) {
			newest = r.Published
		}
	}
	switch {
	case st == nil:
		n.Seen = store.WatchedState{RepoID: w.RepoID, Checked: from.Saved, Latest: newest, Seen: newest}
	case from.Problem == nil && from.Saved.Sub(st.Checked) >= WatchAge:
		n.Seen = store.WatchedState{RepoID: w.RepoID, Checked: from.Saved, Latest: newest, Seen: st.Latest}
	default:
		n.Seen = *st
		if from.Problem == nil {
			n.Seen.Latest = newest
		}
	}
	for _, r := range releases {
		if r.Published.After(n.Latest.Published) {
			n.Latest = r
		}
		if r.Published.After(n.Seen.Seen) {
			n.New++
		}
	}
	return n, nil
}

// shown leaves out the pre-releases, unless they're wanted or there's nothing
// else.
func shown(releases []github.Release, prereleases bool) []github.Release {
	if final, pre := ReleaseKinds(releases); prereleases || !final || !pre {
		return releases
	}
	return slices.DeleteFunc(slices.Clone(releases), func(r github.Release) bool { return r.Prerelease })
}

// ReleaseKinds reports whether there are final releases among releases, and
// pre-releases.
func ReleaseKinds(releases []github.Release) (final, pre bool) {
	for _, r := range releases {
		final, pre = final || !r.Prerelease, pre || r.Prerelease
	}
	return final, pre
}

// Link returns the address of the page to read about the news.
func (n News) Link() string {
	page := "https://github.com/" + n.Project.Owner + "/" + n.Project.Repo
	if n.Latest.Tag == "" {
		return page
	}
	return page + "/releases/tag/" + url.PathEscape(n.Latest.Tag)
}

// FindWatched returns the projects on the watch list that arg names: a
// github.com link, owner/repo, or the repository's name alone.
func FindWatched(c store.Config, arg string) []store.Watched {
	owner, repo, isRef := github.ParseRef(arg)
	var found []store.Watched
	for _, w := range c.Watched {
		if isRef && strings.EqualFold(w.Owner, owner) && strings.EqualFold(w.Repo, repo) || !isRef && strings.EqualFold(w.Repo, arg) {
			found = append(found, w)
		}
	}
	return found
}

// Unwatch takes the project with the ID repoID off the watch list.
func Unwatch(l *store.Lock, d store.Dirs, repoID int64) error {
	err := l.UpdateConfig(d, func(c *store.Config) error {
		c.Watched = slices.DeleteFunc(c.Watched, func(w store.Watched) bool { return w.RepoID == repoID })
		return nil
	})
	if err != nil {
		return err
	}
	return l.UpdateState(d, func(s *store.State) error {
		s.Watched = slices.DeleteFunc(s.Watched, func(w store.WatchedState) bool { return w.RepoID == repoID })
		return nil
	})
}

// SaveSeen records what was shown of the watched projects in news, and the
// names their repositories have now.
func SaveSeen(l *store.Lock, d store.Dirs, news []News) error {
	c, _, err := store.LoadConfig(d)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(news, func(n News) bool { return !slices.Contains(c.Watched, n.Project) }) {
		err := l.UpdateConfig(d, func(c *store.Config) error {
			for _, n := range news {
				for i := range c.Watched {
					if c.Watched[i].RepoID == n.Project.RepoID {
						c.Watched[i] = n.Project
					}
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	s, _, err := store.LoadState(d)
	if err != nil || !slices.ContainsFunc(news, func(n News) bool { return !slices.Contains(s.Watched, n.Seen) }) {
		return err
	}
	return l.UpdateState(d, func(s *store.State) error {
		for _, n := range news {
			s.Watched = slices.DeleteFunc(s.Watched, func(w store.WatchedState) bool { return w.RepoID == n.Seen.RepoID })
			s.Watched = append(s.Watched, n.Seen)
		}
		return nil
	})
}
