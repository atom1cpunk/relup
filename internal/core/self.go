package core

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/atom1cpunk/relup/internal/github"
	"github.com/atom1cpunk/relup/internal/install"
	"github.com/atom1cpunk/relup/internal/store"
	"github.com/atom1cpunk/relup/internal/version"
)

// FindSelf looks for a release of this program itself, from the repository
// repoID, that is newer than current; found is false when there's none. A
// pre-release looks for pre-releases too. Only a file named for its version
// and this processor counts ("relup-0.5.0-linux-amd64"): the releases of
// 0.4.x have the Bash program.
func FindSelf(ctx context.Context, s *github.Session, repoID int64, current, goarch string) (c Candidate, a github.Asset, found bool, err error) {
	match := func(r github.Release, ver string) FileChoice {
		if a, ok := selfAsset(r, ver, goarch); ok {
			return FileChoice{File: a.Name, Kind: Plain}
		}
		return FileChoice{}
	}
	search, err := FindRelease(ctx, s, repoID, ReleaseOptions{Prereleases: strings.Contains(current, "-")}, match)
	if err == nil {
		err = search.From.Problem
	}
	if err != nil {
		return Candidate{}, github.Asset{}, false, err
	}
	best := search.Choice.Best
	if cmp, ok := version.Compare(best.Version, current); !search.Choice.Found() || !ok || cmp <= 0 {
		return Candidate{}, github.Asset{}, false, nil
	}
	a, _ = selfAsset(best.Release, best.Version, goarch)
	return best, a, true, nil
}

func selfAsset(r github.Release, ver, goarch string) (github.Asset, bool) {
	for _, a := range r.Assets {
		if strings.HasSuffix(a.Name, "-"+ver+"-linux-"+goarch) {
			return a, true
		}
	}
	return github.Asset{}, false
}

// selfCheckTime is how long a new version of this program may take to say
// its version.
const selfCheckTime = 20 * time.Second

// PlaceSelf puts the prepared new version of this program in place of the
// running one, at path, once it has run and said that it is that version.
func (in *Installer) PlaceSelf(ctx context.Context, p store.Program, r Ready, path string) (err error) {
	log := in.log(p)
	defer func() {
		if err != nil {
			log.Failed("installing "+r.state.Version, err)
		} else {
			log.Printf("installed %s", r.state.Version)
		}
	}()
	if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("%s isn't there any more", path)
	}
	if err := os.Chmod(r.file, 0o700); err != nil { //nolint:gosec // G302: a program to run
		return err
	}
	runCtx, cancel := context.WithTimeout(ctx, selfCheckTime)
	defer cancel()
	cmd := exec.CommandContext(runCtx, r.file, "--version") //nolint:gosec // G204: the checked download
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	if err != nil {
		return fmt.Errorf("the new version doesn't run: %w", err)
	}
	if said := strings.Fields(string(out)); len(said) != 2 || said[1] != r.state.Version {
		return errors.New("the new version says it's another one: " + strings.TrimSpace(string(out)))
	}
	return ChangeStep(ctx, nil, func(context.Context) error {
		_, err := install.Places{Bin: filepath.Dir(path), Log: log}.PlaceFile(r.file, filepath.Base(path))
		return err
	})
}
