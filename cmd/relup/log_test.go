package main

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

var logStart = regexp.MustCompile(`(?m)^\d{4}-\d\d-\d\d \d\d:\d\d:\d\d \[\d+\] `)

// logText returns the log without times and numbers, and forgets it.
func (w *world) logText() string {
	w.t.Helper()
	data, err := os.ReadFile(w.dirs().LogFile())
	if err != nil {
		w.t.Fatal(err)
	}
	if err := os.Remove(w.dirs().LogFile()); err != nil {
		w.t.Fatal(err)
	}
	return logStart.ReplaceAllString(string(data), "")
}

// wantLog checks that text has the lines want, in that order.
func wantLog(t *testing.T, text string, want ...string) {
	t.Helper()
	rest := text
	for _, line := range want {
		_, after, ok := strings.Cut("\n"+rest, "\n"+line+"\n")
		if !ok {
			t.Errorf("the log has no line %q where it belongs:\n%s", line, text)
			return
		}
		rest = after
	}
}

func TestLogFile(t *testing.T) {
	w := installWorld(t)
	w.mustAdd("tool")
	want := `you ran: relup add o/tool --yes
tool: downloaded tool-linux-amd64 (1 KB), SHA-256 matches GitHub
tool: creating program ~/.local/bin/tool
tool: created program ~/.local/bin/tool
tool: installed 2.0
tool: tracked from now on
finished, exit 0
`
	if diff := cmp.Diff(want, w.logText()); diff != "" {
		t.Errorf("the log of add (-want +got):\n%s", diff)
	}
	info, err := os.Stat(w.dirs().State)
	if err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("the log's folder: %v, %v; want it private", info.Mode(), err)
	}
	w.mustAdd("old")
	wantLog(t, w.logText(), "old: downloaded old-linux-amd64 (1 KB); GitHub has no digest, its size matches")
	if info, err := os.Stat(w.dirs().State); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("%v, %v", info, err)
	}

	w.run("pin", "tool", "1.0")
	w.run("unpin", "tool")
	w.run("skip", "tool", "2.0")
	w.answer("6\nnewer\n", "change", "tool")
	w.answer("4\nnewer\n", "change", "tool")
	w.run("remove", "newer", "--yes")
	wantLog(t, w.logText(),
		"tool: replacing program ~/.local/bin/tool", "tool: replaced program ~/.local/bin/tool", "tool: installed 1.0", "tool: pinned: none → 1.0",
		"tool: pinned: 1.0 → none", "tool: skipped: none → 2.0",
		`you chose "The command: tool": Change what about tool?`, `you typed "newer": New name: `,
		"tool: renamed command ~/.local/bin/tool to ~/.local/bin/newer", "tool: command: tool → newer", "tool: is called newer from now on",
		"newer: deleting command ~/.local/bin/newer", "newer: deleted command ~/.local/bin/newer", "newer: not tracked any more", "newer: uninstalled", "finished, exit 0")
}

// TestLogFolder checks a program in a folder of its own, with a menu entry
// and an icon: every path relup touches is in the log.
func TestLogFolder(t *testing.T) {
	w := installWorld(t)
	bundle := func(v string) []byte {
		return tarWith(t, map[string]string{"app": string(elfHeader(false)) + v, "data.bin": v, "icons/app.svg": "<svg/>"}, "app", "data.bin", "icons/app.svg")
	}
	w.addRelease(30, "app", "app-1.0-linux-amd64.tar", bundle("1"))
	w.mustAdd("app")
	wantLog(t, w.logText(), "app: created folder ~/.local/share/relup/apps/app-1.0",
		"app: created link ~/.local/bin/app to ~/.local/share/relup/apps/app-1.0/app",
		"app: created icon ~/.local/share/relup/icons/app.svg", "app: created menu entry ~/.local/share/applications/relup-app.desktop")
	w.put(filepath.Join(w.dirs().Apps(), "app-1.0", "mine"), "mine")
	w.release(30, "app", "2.0", "app-{v}-linux-amd64.tar", string(bundle("2")))
	w.run("update", "--debug")
	wantLog(t, w.logText(), "app: replaced link ~/.local/bin/app to ~/.local/share/relup/apps/app-2.0/app", "app: replaced icon ~/.local/share/relup/icons/app.svg",
		"app: deleting folder ~/.local/share/relup/apps/app-1.0",
		"app: left ~/.local/share/relup/apps/app-1.0/mine: added or changed since", "app: deleted what relup put in folder ~/.local/share/relup/apps/app-1.0")
	if _, out, _ := w.run("info", "app"); !strings.Contains(out, "Folder\t"+w.dirs().Apps()+"/app-2.0 (3 files)\n") || !strings.Contains(out, "Icon\t"+w.dirs().Data+"/icons/app.svg\n") || !strings.Contains(out, "Menu entry\t") {
		t.Errorf("info = %q, want every file relup manages", out)
	}
	w.logText()
	w.run("remove", "app", "--yes")
	wantLog(t, w.logText(), "app: deleted menu entry ~/.local/share/applications/relup-app.desktop", "app: deleted icon ~/.local/share/relup/icons/app.svg",
		"app: deleted command ~/.local/bin/app", "app: deleted folder ~/.local/share/relup/apps/app-2.0", "app: uninstalled")
}

// TestLogPackages checks that each of several packages in one run of dnf gets
// its own result.
func TestLogPackages(t *testing.T) {
	w := twoPackages(t, "install")
	w.logText()
	// dnf installs only the first.
	dnf, err := w.tools.Path("dnf5")
	if err != nil {
		t.Fatal(err)
	}
	w.put(dnf, "#!/bin/sh\nprintf 'pa\\t(none):2.0-1\\tx86_64\\npb\\t(none):1.0-1\\tx86_64\\n' > \"$HOME/rpmdb\"\nexit 7\n")
	code, stderr := w.answer("", "update", "--quiet")
	if code != exitFailure || !strings.HasSuffix(stderr, "Log: "+w.dirs().LogFile()+"\nThe package tool's log: /var/log/dnf5.log\n") {
		t.Errorf("update = %d, %q; want both logs named", code, stderr)
	}
	wantLog(t, w.logText(), "pa: giving package pa to dnf, 1.0-1 → 2.0-1", "pb: giving package pb to dnf, 1.0-1 → 2.0-1",
		"pa: installed 2.0-1 (dnf exit 7)", "pb: not updated: 1.0-1 is installed (dnf exit 7)",
		"pa: result: updated (before: 1.0, release chosen: 2.0)", "pb: result: failed (before: 1.0, release chosen: 2.0)", "finished, exit 1")
	w.setPackages("pa\t(none):3.0-1\tx86_64\n")
	w.run("list")
	if text := w.logText(); strings.Contains(text, "changed outside") {
		t.Errorf("list, which records nothing, logged a change:\n%s", text)
	}
	w.run("update")
	wantLog(t, w.logText(), "pa: changed outside relup: 2.0-1 → 3.0-1", "pb: changed outside relup: package pb is not installed now, it was 1.0-1")
}

// TestLogSecrets checks that what may be secret never reaches the log.
func TestLogSecrets(t *testing.T) {
	const token = "odd-secret" // GitHub's look like github_pat_…, which is caught too
	for _, tt := range []struct {
		name string
		run  func(*world)
	}{
		{"typed", func(w *world) { w.person, w.stdin = true, token+"\n"; w.run("token", "set") }},
		{"piped", func(w *world) { w.stdin = token + "\n"; w.run("token", "set", "--debug") }},
		{"used", func(w *world) {
			w.stdin = token + "\n"
			w.run("token", "set")
			w.gh.SetToken(token)
			w.run("add", "o/tool", "--debug")
			w.run("add", token)
		}},
		{"rejected", func(w *world) {
			w.vars["GITHUB_TOKEN"] = token
			w.gh.SetToken("other")
			w.run("add", "o/tool", "--debug")
		}},
		{"in the environment, and typed as a program", func(w *world) { w.vars["GITHUB_TOKEN"] = token; w.run("info", token) }},
		{"an unknown command", func(w *world) { w.run(token) }},
		{"one argument too many", func(w *world) { w.run("token", "set", token) }},
		{"an unknown flag", func(w *world) { w.run("token", "--set="+token) }},
		{"a link", func(w *world) { w.run("add", "https://github.com/o/tool?key="+token) }},
		{"a link that isn't one", func(w *world) { w.run("add", `gitlab.com/o/tool?a="b `+token) }},
		{"a link with a password", func(w *world) { w.run("add", "https://me:"+token+"@gitlab.com/o/tool") }},
		{"GitHub's own look", func(w *world) { w.run("info", "ghp_"+strings.Repeat("a", 20)+strings.ReplaceAll(token, "-", "")) }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := installWorld(t)
			tt.run(w)
			text := w.logText()
			if !strings.HasPrefix(text, "you ran: relup") || !strings.Contains(text, "finished, exit ") {
				t.Errorf("the log is %q, want the action", text)
			}
			if strings.Contains(text, token) || strings.Contains(text, "oddsecret") || strings.Contains(strings.ToLower(text), "bearer") {
				t.Errorf("the log has the secret:\n%s", text)
			}
		})
	}
}

// TestLogUnwritable checks that a log that can't be written is said once and
// stops nothing.
func TestLogUnwritable(t *testing.T) {
	w := installWorld(t)
	if err := os.MkdirAll(w.dirs().LogFile(), 0o700); err != nil {
		t.Fatal(err)
	}
	code, _, stderr := w.run("add", "o/tool")
	if body, _ := w.installed("tool"); code != exitOK || body != script2 || strings.Count(stderr, "the log can't be written") != 1 {
		t.Errorf("add = %d, %q, installed %q; want it installed and one warning", code, stderr, body)
	}
	if code, _, stderr := w.run("info", "nothing"); code != exitFailure || strings.Contains(stderr, "Log: ") {
		t.Errorf("info = %d, %q; want no log named", code, stderr)
	}
}

func TestLogDebug(t *testing.T) {
	w := installWorld(t)
	w.gh.SetRateLimit(43, testNow.Add(time.Hour))
	w.run("add", "o/tool", "--debug")
	wantLog(t, w.logText(), "GitHub: asked for /repositories/9/releases: answer 200 (requests left: 41)",
		"o/tool: release v2.0 chosen, file tool-linux-amd64, among tool-linux-amd64")
	w.release(9, "tool", "3.0", "tool-linux-amd64", script2)
	w.run("skip", "tool", "3.0")
	w.logText()
	w.run("check", "--debug")
	wantLog(t, w.logText(), "tool: release v3.0 not chosen: skipped")
	w.run("list", "--debug")
	wantLog(t, w.logText(), "GitHub: /repositories/9/releases: using the answer saved "+testNow.Local().Format(time.DateTime))
	w.run("check")
	if text := w.logText(); text != "you ran: relup check\nfinished, exit 0\n" {
		t.Errorf("without --debug the log is %q", text)
	}
}

// TestLogFailures checks that the log says why an action failed, once, and
// how it was stopped.
func TestLogFailures(t *testing.T) {
	w := installWorld(t)
	w.run("add", "o/page")
	text := w.logText()
	wantLog(t, text, "page: getting page-linux-amd64 failed: page-linux-amd64: it isn't a program", "finished, exit 1")
	if n := strings.Count(text, "it isn't a program"); n != 1 {
		t.Errorf("the log says the failure %d times:\n%s", n, text)
	}
	w.gh.FailNext(1, http.StatusBadGateway)
	w.run("add", "o/tool")
	wantLog(t, w.logText(), "GitHub: /repos/o/tool: answer 502", "told you: GitHub isn't responding: answer 502")
	w.run("remove", "page")
	wantLog(t, w.logText(), "told you: removing needs a person to confirm it, or --yes", "finished, exit 3")

	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(stopError{syscall.SIGINT})
	w.runCtx(ctx, strings.NewReader(""), "update")
	wantLog(t, w.logText(), "stopped by interrupt, exit 130")
}

func TestLogCommand(t *testing.T) {
	w := installWorld(t)
	if code, out, stderr := w.run("log"); code != exitOK || out != "" || stderr != "Nothing is logged yet.\n" {
		t.Errorf("log before anything = %d, %q, %q", code, out, stderr)
	}
	w.addRelease(30, "suite", "suite-1.0-linux-amd64.tar", tarOf(t, "st", []byte(script1)))
	w.mustAdd("tool")
	w.mustAdd("suite") // called st, as its command
	w.run("update")
	w.answer("4\nother\n", "change", "st")
	w.run("remove", "other", "--yes")

	_, out, _ := w.run("log")
	if n := strings.Count(out, "you ran: "); n != 5 || strings.Count(out, "\n\n") != 4 {
		t.Errorf("log shows %d actions, want 5:\n%s", n, out)
	}
	code, out, _ := w.run("log", "other")
	got := logStart.ReplaceAllString(out, "")
	wantLog(t, got, "you ran: relup add o/suite --yes", "suite: downloaded suite-1.0-linux-amd64.tar (2 KB), SHA-256 matches GitHub", "suite: is called st from now on",
		"st: installed 1.0", "you ran: relup update", "st: result: current (before: 1.0, release chosen: 1.0)", "finished, exit 0", "other: uninstalled")
	if code != exitOK || strings.Contains(got, "tool") {
		t.Errorf("log other = %d, with another program's lines:\n%s", code, got)
	}
	if code, out, stderr := w.run("log", "nothing"); code != exitFailure || out != "" || !strings.Contains(stderr, "nothing about nothing") {
		t.Errorf("log nothing = %d, %q, %q", code, out, stderr)
	}
	for range logShown {
		w.run("list")
	}
	if _, out, _ := w.run("log"); strings.Count(out, "you ran: ") != logShown || strings.Contains(out, "add") {
		t.Errorf("log shows %q, want the last %d actions", out, logShown)
	}
}

// TestLogHidden checks that the log says why a program was only tracked.
func TestLogHidden(t *testing.T) {
	w := installWorld(t)
	usr := filepath.Join(t.TempDir(), "usr")
	w.put(filepath.Join(usr, "tool"), "the distribution's")
	w.vars["PATH"] += ":" + usr
	w.mustAdd("tool")
	wantLog(t, w.logText(), "tool: already installed: "+usr+"/tool, version unknown, not from a package",
		"tool: kept; new versions (now 2.0) are only reported", "finished, exit 0")
}

// TestLogAlreadyInstalled checks that the log of an add says what was there,
// what installed it, and what relup did about it.
func TestLogAlreadyInstalled(t *testing.T) {
	t.Run("a package from a file", func(t *testing.T) {
		w := packageWorld(t, thisPackage, "refuse")
		w.setOrigin("@commandline")
		w.mustAdd("send")
		want := `you ran: relup add o/send --yes
send: downloaded Send-1.19.1-linux-x86-64.rpm (1 KB), SHA-256 matches GitHub
send: already installed: package send_app 1.19.1+66-66.fc45, by dnf from a downloaded .rpm
send: tracked from now on; already the newest, nothing installed; download deleted
finished, exit 0
`
		if diff := cmp.Diff(want, w.logText()); diff != "" {
			t.Errorf("the log (-want +got):\n%s", diff)
		}
	})
	t.Run("a newer package", func(t *testing.T) {
		w := packageWorld(t, newerPackage, "refuse")
		w.mustAdd("send")
		wantLog(t, w.logText(), "send: tracked from now on; newer than GitHub's 1.19.1+66-66.fc45, nothing installed; download deleted")
	})
	t.Run("a single file", func(t *testing.T) {
		w := installWorld(t)
		w.put(filepath.Join(w.dirs().Bin, "tool"), script2)
		w.mustAdd("tool")
		want := `you ran: relup add o/tool --yes
tool: already installed: ~/.local/bin/tool 2.0, not from a package
tool: tracked from now on; already the newest, nothing installed
finished, exit 0
`
		if diff := cmp.Diff(want, w.logText()); diff != "" {
			t.Errorf("the log (-want +got):\n%s", diff)
		}
	})
	t.Run("the system's, kept", func(t *testing.T) {
		w, _ := copyWorld(t, "install")
		w.setOrigin("fedora")
		w.answer("1\n", "add", "o/tool")
		want := `you ran: relup add o/tool
tool: already installed: package tool-pkg 1.0-2.fc45, by dnf from "fedora"
tool: you chose to keep it; new versions (now 2.0) are only reported
finished, exit 0
`
		if diff := cmp.Diff(want, w.logText()); diff != "" {
			t.Errorf("the log (-want +got):\n%s", diff)
		}
	})
	t.Run("the system's, no to dnf", func(t *testing.T) {
		w, _ := copyWorld(t, "refuse")
		w.answer("2\n", "add", "o/tool")
		wantLog(t, w.logText(), "tool: you chose to replace it with GitHub's 2.0", "tool: package tool-pkg 1.0-2.fc45 is still installed (dnf exit 1)",
			"tool: kept; new versions (now 2.0) are only reported; download deleted", "finished, exit 1")
	})
	t.Run("no to dnf", func(t *testing.T) {
		w := packageWorld(t, "", "refuse")
		w.answer("", "add", "o/send")
		wantLog(t, w.logText(), "send: not installed (dnf exit 1)", "send: tracked from now on, not installed; download deleted")
	})
}

// TestLogSelfUpdate checks that replacing relup itself is logged.
func TestLogSelfUpdate(t *testing.T) {
	w, _ := selfWorld(t, "0.5.0", map[string]string{"0.6.0": saying("0.6.0")})
	w.run("self-update")
	wantLog(t, w.logText(), "relup: downloaded relup-0.6.0-linux-amd64 (1 KB), SHA-256 matches GitHub", "relup: replaced program ~/relup-itself", "relup: installed 0.6.0")
}

func TestLogLinkPassword(t *testing.T) {
	for _, link := range []string{"https://me:pass@odd-secret@gitlab.com/o/tool", "me:odd-secret@github.com/o/tool"} {
		w := installWorld(t)
		w.run("add", link)
		if text := w.logText(); strings.Contains(text, "odd-secret") {
			t.Errorf("add %s: the log has the password:\n%s", link, text)
		}
	}
}

// TestLogStopBeforeDNF: Ctrl-C while relup asks rpm what's installed, just before it starts dnf.
func TestLogStopBeforeDNF(t *testing.T) {
	w := packageWorld(t, "", "install")
	rpm, err := w.tools.Path("rpm")
	if err != nil {
		t.Fatal(err)
	}
	dnf, err := w.tools.Path("dnf5")
	if err != nil {
		t.Fatal(err)
	}
	// The second -q comes from PlacePackages; the first is CheckPackage's.
	w.put(rpm, `#!/bin/sh
if [ "$1" = -q ]; then
	echo q >> "$HOME/queries"
	[ "$(wc -l < "$HOME/queries")" = 2 ] && { touch "$HOME/second"; sleep 0.5; }
fi
`+fakeRPM+"\n")
	w.put(dnf, "#!/bin/sh\n[ -e \"$HOME/stopped\" ] && touch \"$HOME/late\"\n"+fakeDNF+"\n")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		for ctx.Err() == nil {
			if _, err := os.Stat(filepath.Join(w.home, "second")); err == nil {
				_ = os.WriteFile(filepath.Join(w.home, "stopped"), nil, 0o600)
				cancel()
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()
	w.person = true
	_, _, stderr := w.runCtx(ctx, strings.NewReader(""), "add", "o/send")
	if _, err := os.Stat(filepath.Join(w.home, "late")); err == nil {
		t.Errorf("dnf was started after Ctrl-C: %q\n%s", stderr, w.logText())
	}
}

// TestLogBeforeUnknown: the package database can't be read, the program is installed.
func TestLogBeforeUnknown(t *testing.T) {
	w := packageWorld(t, thisPackage, "refuse")
	w.mustAdd("send")
	w.logText()
	rpm, err := w.tools.Path("rpm")
	if err != nil {
		t.Fatal(err)
	}
	w.put(rpm, "#!/bin/sh\necho broken >&2\nexit 2\n")
	w.run("update")
	if text := w.logText(); strings.Contains(text, "before: not installed") {
		t.Errorf("send 1.19.1 is installed, but the log says it isn't:\n%s", text)
	}
}

// TestLogBeforePackageThere: the package was installed by hand after a script added it.
func TestLogBeforePackageThere(t *testing.T) {
	w := packageWorld(t, "", "install")
	w.run("add", "o/send") // a script: tracked, not installed
	w.setPackages(thisPackage)
	w.logText()
	w.answer("", "update", "send", "--yes")
	if text := w.logText(); strings.Contains(text, "before: not installed") {
		t.Errorf("send was installed already, but the log says it wasn't:\n%s", text)
	}
}

// TestLogBeforeFileThere: an update that recognises the file that is there.
func TestLogBeforeFileThere(t *testing.T) {
	w := installWorld(t)
	w.mustAdd("tool")
	if err := os.Remove(w.dirs().StateFile()); err != nil {
		t.Fatal(err)
	}
	w.put(filepath.Join(w.dirs().Bin, "tool"), script1)
	w.logText()
	w.run("update", "tool", "--yes")
	if text := w.logText(); strings.Contains(text, "before: not installed") {
		t.Errorf("tool 1.0 was there, but the log says it wasn't:\n%s", text)
	}
}

func TestLogTokenLikeName(t *testing.T) {
	w := installWorld(t)
	w.addRelease(30, "nightlight_controller", "nightlight_controller-linux-amd64", []byte(script1))
	w.mustAdd("nightlight_controller")
	code, out, stderr := w.run("log", "nightlight_controller")
	if code != exitOK {
		t.Errorf("log nightlight_controller = %d, %q, %q; want its lines. The log:\n%s", code, out, stderr, w.logText())
	}
}

func TestLogTokenLikeFile(t *testing.T) {
	w := installWorld(t)
	w.addRelease(31, "spotlight", "spotlight_linux_amd64", []byte(script1))
	w.mustAdd("spotlight")
	if text := w.logText(); !strings.Contains(text, "downloaded spotlight_linux_amd64 ") {
		t.Errorf("the log hides the file's name:\n%s", text)
	}
}

// TestLogCheckInTerminal: a check in a terminal that fails for a reason of this computer's.
func TestLogCheckInTerminal(t *testing.T) {
	w := installWorld(t)
	w.mustAdd("tool")
	w.logText()
	if err := os.RemoveAll(w.dirs().GitHubCache()); err != nil {
		t.Fatal(err)
	}
	w.put(w.dirs().GitHubCache(), "")
	w.terminal, w.person = true, true
	code, out, stderr := w.run("check")
	text := w.logText()
	if code == exitFailure && strings.Contains(stderr, "Log: ") && strings.Count(text, "\n") <= 2 {
		t.Errorf("check = %d, %q, %q and points to a log that has no reason:\n%s", code, out, stderr, text)
	}
}

func TestLogDanglingLink(t *testing.T) {
	w := installWorld(t)
	w.addRelease(30, "app", "app-1.0-linux-amd64.tar", tarWith(t, map[string]string{"app": string(elfHeader(false)), "data.bin": "1"}, "app", "data.bin"))
	w.mustAdd("app")
	if err := os.RemoveAll(filepath.Join(w.dirs().Apps(), "app-1.0")); err != nil {
		t.Fatal(err)
	}
	w.logText()
	w.run("update")
	_, err := os.Lstat(filepath.Join(w.dirs().Bin, "app"))
	if text := w.logText(); err == nil && strings.Contains(text, "~/.local/bin/app is gone") {
		t.Errorf("~/.local/bin/app is there, its folder is gone, but the log says:\n%s", text)
	}
}

func TestLogQuestionMark(t *testing.T) {
	w := installWorld(t)
	w.put(filepath.Join(w.dirs().Bin, "tool"), "mine")
	w.answer("y\n", "add", "https://github.com/o/tool?")
	if text := w.logText(); !strings.Contains(text, "Replace it?") {
		t.Errorf("the log hides the question mark:\n%s", text)
	}
}

func TestLogAnswersOfProgram(t *testing.T) {
	w := installWorld(t)
	w.mustAdd("tool")
	w.logText()
	w.answer("1\n", "remove", "tool")
	if _, out, _ := w.run("log", "tool"); !strings.Contains(out, "you chose") {
		t.Errorf("log tool leaves out the answer:\n%s", out)
	}
}

func TestLogNoPersonReason(t *testing.T) {
	w := packageWorld(t, "", "install")
	w.run("add", "o/send")
	if _, out, _ := w.run("log", "send"); !strings.Contains(out, "needs a person") {
		t.Errorf("log send doesn't say why it wasn't installed:\n%s\n%s", out, w.logText())
	}
}

// TestLogChangedOnce checks that a package the system updated is logged once,
// and that the record has its version from then on.
func TestLogChangedOnce(t *testing.T) {
	w := packageWorld(t, thisPackage, "refuse")
	w.mustAdd("send")
	w.setPackages(newerPackage)
	w.logText()
	w.run("update")
	wantLog(t, w.logText(), "send: changed outside relup: 1.19.1+66-66.fc45 → 1.20.0+70-70.fc45")
	if _, st := w.installed("send"); st.PackageVersion != "1.20.0+70-70.fc45" || st.Version != "1.20.0+70" || st.SHA256 != "" {
		t.Errorf("recorded %+v; want the installed package, of no known release", st)
	}
	w.run("update")
	if text := w.logText(); strings.Contains(text, "changed outside") {
		t.Errorf("the same change is logged again:\n%s", text)
	}
}

// TestLogPin checks that pinning an older version isn't logged as an update.
func TestLogPin(t *testing.T) {
	w := installWorld(t)
	w.mustAdd("tool")
	w.run("pin", "tool", "1.0")
	wantLog(t, w.logText(), "tool: result: installed (before: 2.0, release chosen: 1.0)", "tool: pinned: none → 1.0")
}
