package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/atom1cpunk/relup/internal/core"
	"github.com/atom1cpunk/relup/internal/system"
)

// hiddenBy returns the path of the command that a command called command in
// ~/.local/bin would hide, or "".
func (a *app) hiddenBy(command string) string {
	for _, dir := range filepath.SplitList(a.getenv("PATH")) {
		if !filepath.IsAbs(dir) || filepath.Clean(dir) == a.dirs.Bin {
			continue
		}
		path := filepath.Join(dir, command)
		info, err := os.Stat(path) //nolint:gosec // G703: only looked at, in the user's own PATH; the name is checked by core.CheckName
		if err == nil && info.Mode().IsRegular() && info.Mode()&0o111 != 0 {
			return path
		}
	}
	return ""
}

// installedElsewhere refuses a program whose command is installed outside
// relup: what the distribution or the user put there isn't relup's to
// replace, hide or track (GO-PLAN.md §3.3). ok is true when there's none;
// otherwise it has said how to switch, and code is the exit code.
func (a *app) installedElsewhere(ctx context.Context, sys *system.System, command string) (ok bool, code int) {
	path := a.hiddenBy(command)
	if path == "" {
		return true, exitOK
	}
	pkg, err := sys.Owner(ctx, path)
	if ctx.Err() != nil {
		return false, exitFailure // stopped: main's exit code says how
	}
	if err != nil {
		return false, a.fail("%v", err)
	}
	what, first := path, "remove that one"
	if pkg.Name != "" {
		what += " (" + core.DescribePackage(ctx, sys, pkg) + ")"
		first = fmt.Sprintf("uninstall it with '%s'", sys.RemoveCommand(pkg.Name))
	}
	return false, a.fail("%s is already installed, as %s. To use GitHub's, %s, then add it again", command, what, first)
}
