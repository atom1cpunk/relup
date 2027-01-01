package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/atom1cpunk/relup/internal/system"
)

// Systems to choose for, from their real os-release files.
var (
	fedora45   = Target{system.RPM, "amd64", system.OSRelease{ID: "fedora", VersionID: "45"}}
	fedoraARM  = Target{system.RPM, "arm64", system.OSRelease{ID: "fedora", VersionID: "45"}}
	debian13   = Target{system.Deb, "amd64", system.OSRelease{ID: "debian", VersionID: "13", Codename: "trixie"}}
	debian12   = Target{system.Deb, "amd64", system.OSRelease{ID: "debian", VersionID: "12", Codename: "bookworm"}}
	debianARM  = Target{system.Deb, "arm64", system.OSRelease{ID: "debian", VersionID: "13", Codename: "trixie"}}
	ubuntu2204 = Target{system.Deb, "amd64", system.OSRelease{ID: "ubuntu", IDLike: []string{"debian"}, VersionID: "22.04", Codename: "jammy", UbuntuCodename: "jammy"}}
	mint21     = Target{system.Deb, "amd64", system.OSRelease{ID: "linuxmint", IDLike: []string{"ubuntu", "debian"}, VersionID: "21.3", Codename: "virginia", UbuntuCodename: "jammy"}}
	lmde7      = Target{system.Deb, "amd64", system.OSRelease{ID: "linuxmint", IDLike: []string{"debian"}, VersionID: "7", Codename: "gigi", DebianCodename: "trixie"}}
	archLinux  = Target{system.Pacman, "amd64", system.OSRelease{ID: "arch"}}
	archARM    = Target{system.Pacman, "arm64", system.OSRelease{ID: "arch"}}
	unknownOS  = Target{system.None, "amd64", system.OSRelease{ID: "gentoo"}}
)

// releaseFiles returns the file names of a real release, saved in
// testdata/files (each project's newest release on 2026-12-15).
func releaseFiles(t *testing.T, project string) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "files", project+".txt"))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for line := range strings.Lines(string(data)) {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
			names = append(names, line)
		}
	}
	return names
}

func TestChooseFileRealReleases(t *testing.T) {
	tests := []struct {
		project string
		version string
		target  Target
		opts    FileOptions
		want    FileChoice
	}{
		// ripgrep: a deb, and gnu and musl archives (musl is static).
		{"BurntSushi_ripgrep", "16.0.0", debian13, FileOptions{}, FileChoice{File: "ripgrep_16.0.0-1_amd64.deb", Kind: Package}},
		{"BurntSushi_ripgrep", "16.0.0", fedora45, FileOptions{}, FileChoice{File: "ripgrep-16.0.0-x86_64-unknown-linux-musl.tar.gz", Kind: Archive}},
		{"BurntSushi_ripgrep", "16.0.0", fedoraARM, FileOptions{}, FileChoice{File: "ripgrep-16.0.0-aarch64-unknown-linux-musl.tar.gz", Kind: Archive}},
		{"BurntSushi_ripgrep", "16.0.0", debian13, FileOptions{SingleFile: true}, FileChoice{File: "ripgrep-16.0.0-x86_64-unknown-linux-musl.tar.gz", Kind: Archive}},
		{"BurntSushi_ripgrep", "16.0.0", unknownOS, FileOptions{}, FileChoice{File: "ripgrep-16.0.0-x86_64-unknown-linux-musl.tar.gz", Kind: Archive}},
		// KeePassXC: AppImages with and without a build number (0.4.0's
		// fix), and a Windows zip named only "x64".
		{"keepassxreboot_keepassxc", "2.8.0", fedora45, FileOptions{}, FileChoice{File: "KeePassXC-2.8.0-1-x86_64.AppImage", Kind: AppImage}},
		{"keepassxreboot_keepassxc", "2.8.0", archARM, FileOptions{}, FileChoice{File: "KeePassXC-2.8.0-1-aarch64.AppImage", Kind: AppImage}},
		// Cryptomator: a pre-release's AppImages.
		{"cryptomator_cryptomator", "1.20.0-beta3", debian13, FileOptions{}, FileChoice{File: "cryptomator-1.20.0-beta3-x86_64.AppImage", Kind: AppImage}},
		// fastfetch: "polyfilled" builds are a real difference: ask.
		{"fastfetch-cli_fastfetch", "2.72.0", fedora45, FileOptions{}, FileChoice{Ask: []string{"fastfetch-linux-amd64-polyfilled.rpm", "fastfetch-linux-amd64.rpm"}, Kind: Package}},
		{"fastfetch-cli_fastfetch", "2.72.0", debianARM, FileOptions{}, FileChoice{Ask: []string{"fastfetch-linux-aarch64-polyfilled.deb", "fastfetch-linux-aarch64.deb"}, Kind: Package}},
		// drawio: amd64 deb, x86_64 rpm and AppImage, a Windows zip.
		{"jgraph_drawio-desktop", "32.8.8", fedora45, FileOptions{}, FileChoice{File: "drawio-x86_64-32.8.8.rpm", Kind: Package}},
		{"jgraph_drawio-desktop", "32.8.8", debian13, FileOptions{}, FileChoice{File: "drawio-amd64-32.8.8.deb", Kind: Package}},
		{"jgraph_drawio-desktop", "32.8.8", fedoraARM, FileOptions{}, FileChoice{File: "drawio-aarch64-32.8.8.rpm", Kind: Package}},
		{"jgraph_drawio-desktop", "32.8.8", archLinux, FileOptions{}, FileChoice{File: "drawio-x86_64-32.8.8.AppImage", Kind: AppImage}},
		// LocalSend: "x86-64" and "arm-64"; the app and its CLI are two
		// programs: ask.
		{"localsend_localsend", "1.19.1", fedora45, FileOptions{}, FileChoice{File: "LocalSend-1.19.1-linux-x86-64.rpm", Kind: Package}},
		{"localsend_localsend", "1.19.1", debianARM, FileOptions{}, FileChoice{File: "LocalSend-1.19.1-linux-arm-64.deb", Kind: Package}},
		{"localsend_localsend", "1.19.1", archLinux, FileOptions{}, FileChoice{File: "LocalSend-1.19.1-linux-x86-64.AppImage", Kind: AppImage}},
		{"localsend_localsend", "1.19.1", archARM, FileOptions{}, FileChoice{Ask: []string{"LocalSend-1.19.1-linux-arm-64.tar.gz", "LocalSend-CLI-1.19.1-linux-arm-64-musl.tar.gz", "LocalSend-CLI-1.19.1-linux-arm-64.tar.gz"}, Kind: Archive}},
		// RustDesk: an rpm for openSUSE (another distribution), a "sciter"
		// deb (a real difference), an Arch package.
		{"rustdesk_rustdesk", "1.5.5", fedora45, FileOptions{}, FileChoice{File: "rustdesk-1.5.5-0.x86_64.rpm", Kind: Package}},
		{"rustdesk_rustdesk", "1.5.5", fedoraARM, FileOptions{}, FileChoice{File: "rustdesk-1.5.5-0.aarch64.rpm", Kind: Package}},
		{"rustdesk_rustdesk", "1.5.5", debian13, FileOptions{}, FileChoice{Ask: []string{"rustdesk-1.5.5-x86_64-sciter.deb", "rustdesk-1.5.5-x86_64.deb"}, Kind: Package}},
		{"rustdesk_rustdesk", "1.5.5", archLinux, FileOptions{}, FileChoice{File: "rustdesk-1.5.5-0-x86_64.pkg.tar.zst", Kind: Package}},
		// bat: a musl deb, for dpkg's architecture musl-linux-amd64, and the
		// system's own.
		{"sharkdp_bat", "0.27.0", debian13, FileOptions{}, FileChoice{File: "bat_0.27.0_amd64.deb", Kind: Package}},
		{"sharkdp_bat", "0.27.0", fedora45, FileOptions{}, FileChoice{File: "bat-v0.27.0-x86_64-unknown-linux-musl.tar.gz", Kind: Archive}},
		// chezmoi: rpms for 12 processors, every package format, plain
		// programs.
		{"twpayne_chezmoi", "2.75.0", fedora45, FileOptions{}, FileChoice{File: "chezmoi-2.75.0-x86_64.rpm", Kind: Package}},
		{"twpayne_chezmoi", "2.75.0", debian13, FileOptions{}, FileChoice{File: "chezmoi_2.75.0_linux_amd64.deb", Kind: Package}},
		{"twpayne_chezmoi", "2.75.0", archLinux, FileOptions{}, FileChoice{File: "chezmoi_2.75.0_linux_amd64.pkg.tar.zst", Kind: Package}},
		{"twpayne_chezmoi", "2.75.0", fedora45, FileOptions{SingleFile: true}, FileChoice{File: "chezmoi-linux-amd64-musl", Kind: Plain}},
		// WezTerm: a package per distribution release.
		{"wezterm_wezterm", "20240203-110809-5046fc22", fedora45, FileOptions{}, FileChoice{Ask: []string{
			"wezterm-20240203_110809_5046fc22-1.fedora37.x86_64.rpm",
			"wezterm-20240203_110809_5046fc22-1.fedora38.x86_64.rpm",
			"wezterm-20240203_110809_5046fc22-1.fedora39.x86_64.rpm",
		}, Kind: Package}},
		{"wezterm_wezterm", "20240203-110809-5046fc22", debian12, FileOptions{}, FileChoice{File: "wezterm-20240203-110809-5046fc22.Debian12.deb", Kind: Package}},
		{"wezterm_wezterm", "20240203-110809-5046fc22", ubuntu2204, FileOptions{}, FileChoice{File: "wezterm-20240203-110809-5046fc22.Ubuntu22.04.deb", Kind: Package}},
		{"wezterm_wezterm", "20240203-110809-5046fc22", debian13, FileOptions{}, FileChoice{Ask: []string{
			"wezterm-20240203-110809-5046fc22.Debian10.deb",
			"wezterm-20240203-110809-5046fc22.Debian11.deb",
			"wezterm-20240203-110809-5046fc22.Debian12.deb",
		}, Kind: Package}},
		// Mint's os-release gives Ubuntu's codename only: a version number
		// means asking.
		{"wezterm_wezterm", "20240203-110809-5046fc22", mint21, FileOptions{}, FileChoice{Ask: []string{
			"wezterm-20240203-110809-5046fc22.Ubuntu20.04.deb",
			"wezterm-20240203-110809-5046fc22.Ubuntu22.04.deb",
		}, Kind: Package}},
		// Every Linux file is tagged for Debian or Ubuntu: nothing on Arch.
		{"wezterm_wezterm", "20240203-110809-5046fc22", archLinux, FileOptions{}, FileChoice{}},
		// Zen: AppImages and archives, update files (.mar) that aren't
		// programs.
		{"zen-browser_desktop", "1.26b", fedora45, FileOptions{}, FileChoice{File: "zen-x86_64.AppImage", Kind: AppImage}},
		{"zen-browser_desktop", "1.26b", fedora45, FileOptions{SingleFile: true}, FileChoice{File: "zen-x86_64.AppImage", Kind: AppImage}},
	}
	for _, tt := range tests {
		got := ChooseFile(releaseFiles(t, tt.project), tt.version, tt.target, tt.opts)
		if diff := cmp.Diff(tt.want, got); diff != "" {
			t.Errorf("ChooseFile(%s, %s on %s/%s, %+v) differs (-want +got):\n%s", tt.project, tt.version, tt.target.OS.ID, tt.target.GoArch, tt.opts, diff)
		}
	}
}

func TestChooseFile(t *testing.T) {
	tests := []struct {
		name   string
		files  []string
		target Target
		want   FileChoice
	}{
		{
			name:   "tagged for this release wins over untagged",
			files:  []string{"app-1.0.x86_64.rpm", "app-1.0.fc45.x86_64.rpm", "app-1.0.fc44.x86_64.rpm"},
			target: fedora45,
			want:   FileChoice{File: "app-1.0.fc45.x86_64.rpm", Kind: Package},
		},
		{
			name:   "untagged over another release",
			files:  []string{"app-1.0.x86_64.rpm", "app-1.0.fc44.x86_64.rpm"},
			target: fedora45,
			want:   FileChoice{File: "app-1.0.x86_64.rpm", Kind: Package},
		},
		{
			name:   "only another release: ask, even for one",
			files:  []string{"app-1.0.fc44.x86_64.rpm", "app-1.0.x86_64.AppImage"},
			target: fedora45,
			want:   FileChoice{Ask: []string{"app-1.0.fc44.x86_64.rpm"}, Kind: Package},
		},
		{
			name:   "never RHEL's",
			files:  []string{"app-1.0.el9.x86_64.rpm", "app-1.0-x86_64.AppImage"},
			target: fedora45,
			want:   FileChoice{File: "app-1.0-x86_64.AppImage", Kind: AppImage},
		},
		{
			name:   "Debian's security build number names the release",
			files:  []string{"app_1.0+deb13u1_amd64.deb", "app_1.0+deb12u1_amd64.deb"},
			target: debian13,
			want:   FileChoice{File: "app_1.0+deb13u1_amd64.deb", Kind: Package},
		},
		{
			name:   "Mint by Ubuntu's codename",
			files:  []string{"app_1.0~noble_amd64.deb", "app_1.0~jammy_amd64.deb"},
			target: mint21,
			want:   FileChoice{File: "app_1.0~jammy_amd64.deb", Kind: Package},
		},
		{
			name:   "LMDE takes Debian's, never Ubuntu's",
			files:  []string{"app_1.0-trixie_amd64.deb", "app_1.0-noble_amd64.deb", "app_1.0-bookworm_amd64.deb"},
			target: lmde7,
			want:   FileChoice{File: "app_1.0-trixie_amd64.deb", Kind: Package},
		},
		{
			name:   "Ubuntu never takes Debian's",
			files:  []string{"app-1.0-debian13_amd64.deb"},
			target: ubuntu2204,
		},
		{
			name:   "a package in another format is never used",
			files:  []string{"app-1.0.x86_64.rpm", "app-1.0-x86_64.pkg.tar.zst"},
			target: debian13,
		},
		{
			name:   "no file for this processor",
			files:  []string{"app-1.0-aarch64.AppImage", "app-1.0-armv7l.tar.gz", "app-1.0-i686.tar.gz", "app-1.0-riscv64gc.tar.gz"},
			target: fedora45,
		},
		{
			name:   "metadata, signatures and other systems are never programs",
			files:  []string{"SHA256SUMS", "app.AppImage.sig", "app.AppImage.asc", "app-1.0-src.tar.gz", "app-1.0.src.rpm", "app-debuginfo-1.0.x86_64.rpm", "app.exe", "app-darwin-amd64", "app-windows-amd64", "app.flatpak", "app.snap", "app.apk", "app.sbom.json", "latest-linux.yml"},
			target: fedora45,
		},
		{
			name:   "a plain program",
			files:  []string{"tool-linux-amd64", "tool-linux-arm64", "tool-darwin-amd64", "tool-windows-amd64.exe"},
			target: fedora45,
			want:   FileChoice{File: "tool-linux-amd64", Kind: Plain},
		},
		{
			name:   "a program naming no system when nothing names Linux",
			files:  []string{"tool", "tool.exe"},
			target: archLinux,
			want:   FileChoice{File: "tool", Kind: Plain},
		},
		{
			name:   "an archive naming no system is left out when others name Linux",
			files:  []string{"tool-1.0.tar.gz", "tool-1.0-linux-x86_64.tar.gz"},
			target: archLinux,
			want:   FileChoice{File: "tool-1.0-linux-x86_64.tar.gz", Kind: Archive},
		},
		{
			name:   "a zip must name Linux",
			files:  []string{"tool-1.0-x64.zip"},
			target: archLinux,
		},
		{
			name:   "a plain program, then an AppImage, then an archive",
			files:  []string{"tool-1.0-linux-x86_64.tar.gz", "tool-1.0-x86_64.AppImage", "tool-1.0-linux-x86_64"},
			target: archLinux,
			want:   FileChoice{File: "tool-1.0-linux-x86_64", Kind: Plain},
		},
		{
			name:   "naming this processor over naming none",
			files:  []string{"tool-1.0.AppImage", "tool-1.0-x86_64.AppImage"},
			target: archLinux,
			want:   FileChoice{File: "tool-1.0-x86_64.AppImage", Kind: AppImage},
		},
		{
			name:   "two files the same in every way relup reads: ask",
			files:  []string{"tool-1.0-x86_64.AppImage", "Tool-1.0-x86_64.AppImage"},
			target: archLinux,
			want:   FileChoice{Ask: []string{"Tool-1.0-x86_64.AppImage", "tool-1.0-x86_64.AppImage"}, Kind: AppImage},
		},
		{
			name:   "the highest build number",
			files:  []string{"tool-1.0-x86_64.AppImage", "tool-1.0-2-x86_64.AppImage", "tool-1.0-1-x86_64.AppImage"},
			target: archLinux,
			want:   FileChoice{File: "tool-1.0-2-x86_64.AppImage", Kind: AppImage},
		},
		{
			name:   "noarch packages",
			files:  []string{"tool-1.0-1.noarch.rpm"},
			target: fedoraARM,
			want:   FileChoice{File: "tool-1.0-1.noarch.rpm", Kind: Package},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ChooseFile(tt.files, "1.0", tt.target, FileOptions{})
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("ChooseFile(%q) differs (-want +got):\n%s", tt.files, diff)
			}
		})
	}
}

func TestTokens(t *testing.T) {
	tests := []struct {
		in   string
		want []string
	}{
		{"keepassxc-2.8.0-1-x86_64.appimage", []string{"keepassxc", "2.8.0", "1", "x8664", "appimage"}},
		{"wezterm-20240203-110809-5046fc22.ubuntu20.04.deb", []string{"wezterm", "20240203", "110809", "5046fc22", "ubuntu20.04", "deb"}},
		{"localsend-1.19.1-linux-arm-64.deb", []string{"localsend", "1.19.1", "linux", "arm64", "deb"}},
		{"app.1.fc45.x86_64.rpm", []string{"app", "1", "fc45", "x8664", "rpm"}},
		{"", nil},
	}
	for _, tt := range tests {
		if diff := cmp.Diff(tt.want, tokens(tt.in)); diff != "" {
			t.Errorf("tokens(%q) differs (-want +got):\n%s", tt.in, diff)
		}
	}
}

func FuzzChooseFile(f *testing.F) {
	f.Add("app-1.0-x86_64.AppImage\napp_1.0_amd64.deb\napp-1.0.fc45.x86_64.rpm", "1.0")
	f.Add("wezterm-20240203_110809_5046fc22-1.fedora39.x86_64.rpm", "20240203-110809-5046fc22")
	f.Fuzz(func(t *testing.T, list, version string) {
		names := strings.Split(list, "\n")
		for _, target := range []Target{fedora45, debian13, mint21, lmde7, archLinux, unknownOS} {
			c := ChooseFile(names, version, target, FileOptions{})
			if c.File != "" && len(c.Ask) > 0 {
				t.Fatalf("ChooseFile(%q) = %+v: both a file and a question", names, c)
			}
			for _, n := range append(c.Ask, c.File) {
				if n != "" && !strings.Contains(list, n) {
					t.Fatalf("ChooseFile(%q) chose %q, not one of the files", names, n)
				}
			}
		}
	})
}

// TestChooseFileArchiveEnding checks that one build in two kinds of archive
// isn't asked about, and that different builds still are.
func TestChooseFileArchiveEnding(t *testing.T) {
	const eza = "eza_x86_64-unknown-linux-gnu"
	for _, tt := range []struct {
		files []string
		want  FileChoice
	}{
		{[]string{eza + ".zip", eza + ".tar.gz"}, FileChoice{File: eza + ".tar.gz", Kind: Archive}},
		{[]string{ // eza's own release: Windows left out, musl over gnu
			"eza.exe_x86_64-pc-windows-gnu.tar.gz", "eza.exe_x86_64-pc-windows-gnu.zip", eza + ".tar.gz", eza + ".zip",
			"eza_x86_64-unknown-linux-musl.tar.gz", "eza_x86_64-unknown-linux-musl.zip",
		}, FileChoice{File: "eza_x86_64-unknown-linux-musl.tar.gz", Kind: Archive}},
		{[]string{"app-linux.tar.xz", "app-linux.zip"}, FileChoice{File: "app-linux.tar.xz", Kind: Archive}},
		{[]string{"app-linux.tar.gz", "app-full-linux.zip"}, FileChoice{Ask: []string{"app-full-linux.zip", "app-linux.tar.gz"}, Kind: Archive}},
	} {
		if diff := cmp.Diff(tt.want, ChooseFile(tt.files, "1.0", fedora45, FileOptions{})); diff != "" {
			t.Errorf("ChooseFile(%v) (-want +got):\n%s", tt.files, diff)
		}
	}
}

// TestChooseFileOtherDistribution checks that a package for another distribution
// is never taken, with the names LizardByte/Sunshine and kasmtech/KasmVNC give theirs.
func TestChooseFileOtherDistribution(t *testing.T) {
	for _, tt := range []struct {
		name, version string
		os            system.OSRelease
		names         []string
		notThis       string
	}{
		{"Debian's on Mint 22", "2026.914.233613",
			system.OSRelease{ID: "linuxmint", IDLike: []string{"ubuntu", "debian"}, VersionID: "22.2", Codename: "zara", UbuntuCodename: "noble"},
			[]string{
				"sunshine_2026.914.233613-1+debiantrixie_amd64.deb", "sunshine_2026.914.233613-1+ubuntu22.04_amd64.deb",
				"sunshine_2026.914.233613-1+ubuntu24.04_amd64.deb", "sunshine_2026.914.233613-1+ubuntu26.04_amd64.deb",
				"sunshine_2026.914.233613-1+ubuntu26.10_amd64.deb",
			}, "sunshine_2026.914.233613-1+debiantrixie_amd64.deb"},
		{"Kali's on Ubuntu 26.10", "1.5.2",
			system.OSRelease{ID: "ubuntu", IDLike: []string{"debian"}, VersionID: "26.10", Codename: "stonking", UbuntuCodename: "stonking"},
			[]string{
				"kasmvncserver_debian_bookworm_1.5.2_amd64.deb", "kasmvncserver_debian_bullseye_1.5.2_amd64.deb", "kasmvncserver_debian_trixie_1.5.2_amd64.deb",
				"kasmvncserver_kali_kali-rolling_1.5.2_amd64.deb", "kasmvncserver_ubuntu_focal_1.5.2_amd64.deb", "kasmvncserver_ubuntu_jammy_1.5.2_amd64.deb",
				"kasmvncserver_ubuntu_noble_1.5.2_amd64.deb", "kasmvncserver_ubuntu_resolute_1.5.2_amd64.deb",
			}, "kasmvncserver_kali_kali-rolling_1.5.2_amd64.deb"},
	} {
		got := ChooseFile(tt.names, tt.version, Target{system.Deb, "amd64", tt.os}, FileOptions{})
		if got.File == tt.notThis {
			t.Errorf("%s: ChooseFile() = %+v, want this system's files to ask about", tt.name, got)
		}
	}
}

// Moonfin writes the processor straight after the system: "LinuxARM64".
func TestChooseFileGluedProcessor(t *testing.T) {
	var names []string
	for _, a := range []string{"Linux", "LinuxARM64"} {
		for _, e := range []string{"AppImage", "deb", "flatpak", "rpm", "snap", "tar.gz"} {
			names = append(names, "Moonfin_"+a+"_v3.2.0."+e)
		}
	}
	names = append(names, "Moonfin_WindowsARM64_v3.2.0.exe", "Moonfin_Windows_v3.2.0.exe", "Moonfin_macOS_v3.2.0.dmg")
	for _, c := range []struct {
		f              system.Format
		id, arch, want string
	}{
		{system.RPM, "fedora", "amd64", "Moonfin_Linux_v3.2.0.rpm"},
		{system.RPM, "fedora", "arm64", "Moonfin_LinuxARM64_v3.2.0.rpm"},
		{system.Deb, "debian", "amd64", "Moonfin_Linux_v3.2.0.deb"},
		{system.Deb, "debian", "arm64", "Moonfin_LinuxARM64_v3.2.0.deb"},
		{system.Pacman, "arch", "amd64", "Moonfin_Linux_v3.2.0.AppImage"},
		{system.Pacman, "arch", "arm64", "Moonfin_LinuxARM64_v3.2.0.AppImage"},
	} {
		got := ChooseFile(names, "3.2.0", Target{c.f, c.arch, system.OSRelease{ID: c.id}}, FileOptions{})
		if got.File != c.want {
			t.Errorf("%s %s: ChooseFile = %+v, want %s", c.id, c.arch, got, c.want)
		}
	}
	got := ChooseFile([]string{"app-macosarm64.tar.gz", "app-windowsx64.tar.gz"}, "1", Target{system.RPM, "amd64", system.OSRelease{ID: "fedora"}}, FileOptions{})
	if got.Found() {
		t.Errorf("macOS/Windows only: ChooseFile = %+v, want none", got)
	}
}
