package version

import (
	"strings"
	"testing"
)

func TestCompare(t *testing.T) {
	tests := []struct {
		a, b   string
		want   int
		wantOK bool
	}{
		// Numbers, part by part (KeePassXC, date versions, huge numbers).
		{"2.8.0", "2.7.10", 1, true},
		{"1.10", "1.9", 1, true},
		{"1.0.0", "1.0.0", 0, true},
		{"2026.12.01", "2026.12.1", 0, true},
		{"2026.12.01", "2026.11.30", 1, true},
		{"1.010", "1.10", 0, true},
		{"99999999999999999999.1", "99999999999999999998.9", 1, true},
		{"20240203-110809-5046fc22", "20230712-072601-f4abf8fd", 1, true}, // WezTerm

		// Missing numbers are zeros.
		{"1.0", "1.0.0", 0, true},
		{"1", "1.0.0.0", 0, true},
		{"1.0.1", "1.0", 1, true},
		{"1.0", "1.0.1", -1, true},

		// Pre-releases (Electron, Syncthing).
		{"46.0.0-alpha.16", "46.0.0-beta.1", -1, true},
		{"46.0.0-beta.4", "46.0.0-beta.10", -1, true},
		{"2.0.0-rc.22", "1.30.0-rc.2", 1, true},
		{"2.0.0-rc.1", "2.0.0", -1, true},
		{"2.0.0", "2.0.0-rc.1", 1, true},
		{"1.0-dev", "1.0-alpha", -1, true},
		{"1.0-alpha", "1.0-beta", -1, true},
		{"1.0-beta", "1.0-pre", -1, true},
		{"1.0-pre", "1.0-rc", -1, true},
		{"1.0-rc", "1.0", -1, true},
		{"1.0.0-beta", "1.0", -1, true},
		{"1.0.1", "1.0beta", 1, true},
		{"1.0beta", "1.0.1", -1, true},

		// The equal forms (5b.2).
		{"1.0.0-beta.1", "1.0.0beta1", 0, true},
		{"1.0.0-beta.1", "1.0.0-beta-1", 0, true},
		{"1.0-RC1", "1.0-rc.1", 0, true},
		{"2.0.0rc1", "2.0.0-rc.1", 0, true},

		// rpm and Debian: "~" before, "^" after.
		{"1.2.3~beta1", "1.2.3-beta.1", 0, true},
		{"1.2.3~git5", "1.2.3", -1, true},
		{"1.2.3~git5", "1.2.3-alpha", -1, true},
		{"1.2.3~1", "1.2.3", -1, true},
		{"1.2.3^git5", "1.2.3", 1, true},

		// Other letters compare as text, after the numbers (OpenSSL).
		{"1.1.1b", "1.1.1c", -1, true},
		{"1.1.1", "1.1.1b", -1, true},
		{"1.0-linux", "1.0-mac", -1, true},

		// Can't be compared reliably.
		{"1.25b", "1.25.1", 0, false},
		{"1.25.1", "1.25b", 0, false},
		{"1.0-linux", "1.0.1", 0, false},
	}
	for _, tt := range tests {
		got, ok := Compare(tt.a, tt.b)
		if got != tt.want || ok != tt.wantOK {
			t.Errorf("Compare(%q, %q) = %d, %v; want %d, %v", tt.a, tt.b, got, ok, tt.want, tt.wantOK)
		}
	}
}

func TestFromTag(t *testing.T) {
	tests := []struct {
		tag    string
		want   string
		wantOK bool
	}{
		{"v2.8.0", "2.8.0", true},
		{"2.8.0", "2.8.0", true},
		{"V1.0", "1.0", true},
		{"v2.0.0-rc.22", "2.0.0-rc.22", true},
		{"1.2.3+build.5", "1.2.3+build.5", true},
		{"20240203-110809-5046fc22", "20240203-110809-5046fc22", true},
		{"1.17.12b", "1.17.12b", true},
		{"v1_2_3", "1_2_3", true},

		// No version: rolling tags, prefixes (removed earlier, 4c), empty.
		{"twilight", "", false},
		{"nightly", "", false},
		{"auth-v4.4.27", "", false},
		{"M158.0.8127.41", "", false},
		{"v", "", false},
		{"", "", false},
		{"vv1.0", "", false},
		{"v-1.0", "", false},
		{"v.1", "", false},

		// Characters a version may not have (15.1).
		{"v1.0$(touch x)", "", false},
		{"v1.0`x`", "", false},
		{"v1.0 ", "", false},
		{"v1.0/../../x", "", false},
		{"v1.0~beta", "", false},
		{"v1.0\x00", "", false},
		{"v1.0\u202e", "", false},
		{"v1.0é", "", false},
	}
	for _, tt := range tests {
		got, ok := FromTag(tt.tag)
		if got != tt.want || ok != tt.wantOK {
			t.Errorf("FromTag(%q) = %q, %v; want %q, %v", tt.tag, got, ok, tt.want, tt.wantOK)
		}
	}
}

func TestFromPackage(t *testing.T) {
	tests := []struct {
		name string
		from func(string) string
		in   string
		want string
	}{
		{"rpm", FromRPM, "2:1.2.3-1.fc45", "1.2.3"},
		{"rpm", FromRPM, "1.2.3~beta1-0.1.fc45", "1.2.3~beta1"},
		{"rpm", FromRPM, "1.5.5-0", "1.5.5"},
		{"rpm", FromRPM, "20240203_110809_5046fc22-1.fedora39", "20240203_110809_5046fc22"},
		{"deb", FromDeb, "1:2.8.0+dfsg-1ubuntu1", "2.8.0+dfsg"},
		{"deb", FromDeb, "1.19.7-0ppa1", "1.19.7"},
		{"deb", FromDeb, "20240203-110809-5046fc22-1", "20240203-110809-5046fc22"},
		{"deb", FromDeb, "1.0", "1.0"}, // a native package: no revision
		{"pacman", FromPacman, "1:1.2.3-2", "1.2.3"},
		{"pacman", FromPacman, "1.5.5-0", "1.5.5"},
		{"pacman", FromPacman, ":1.0", ":1.0"}, // no epoch number: left as it is
	}
	for _, tt := range tests {
		if got := tt.from(tt.in); got != tt.want {
			t.Errorf("From%s(%q) = %q, want %q", strings.ToUpper(tt.name[:1])+tt.name[1:], tt.in, got, tt.want)
		}
	}
}

// TestPackageAgainstTag checks the plan's example (5b.5): a package built
// from v1.2.3 is the tag's version, whatever its epoch and release.
func TestPackageAgainstTag(t *testing.T) {
	tag, _ := FromTag("v1.2.3")
	for _, installed := range []string{FromRPM("2:1.2.3-1.fc45"), FromDeb("1:1.2.3-1"), FromPacman("1.2.3-3")} {
		if got, ok := Compare(installed, tag); got != 0 || !ok {
			t.Errorf("Compare(%q, %q) = %d, %v; want 0, true", installed, tag, got, ok)
		}
	}
	beta, _ := FromTag("v1.2.3-beta.1")
	if got, ok := Compare(FromRPM("1.2.3~beta1-1.fc45"), beta); got != 0 || !ok {
		t.Errorf("Compare(rpm 1.2.3~beta1, tag %q) = %d, %v; want 0, true", beta, got, ok)
	}
}

func FuzzCompare(f *testing.F) {
	for _, s := range [][2]string{
		{"2.8.0", "2.7.10"}, {"1.0", "1.0.0"}, {"1.0-rc1", "1.0"}, {"1.2.3~git5", "1.2.3"},
		{"1.25b", "1.25.1"}, {"1.1.1b", "1.1.1c"}, {"20240203-110809-5046fc22", "x"},
	} {
		f.Add(s[0], s[1])
	}
	f.Fuzz(func(t *testing.T, a, b string) {
		ab, okAB := Compare(a, b)
		ba, okBA := Compare(b, a)
		if okAB != okBA || (okAB && ab != -ba) {
			t.Errorf("Compare(%q, %q) = %d, %v but Compare(%q, %q) = %d, %v", a, b, ab, okAB, b, a, ba, okBA)
		}
		if !okAB && ab != 0 {
			t.Errorf("Compare(%q, %q) = %d, false; want 0 when not reliable", a, b, ab)
		}
		if c, ok := Compare(a, a); c != 0 || !ok {
			t.Errorf("Compare(%q, itself) = %d, %v; want 0, true", a, c, ok)
		}
	})
}

func FuzzFromTag(f *testing.F) {
	for _, s := range []string{"v2.8.0", "twilight", "v1.0$(x)", "1.2.3+b", "V1"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, tag string) {
		v, ok := FromTag(tag)
		if !ok {
			if v != "" {
				t.Errorf("FromTag(%q) = %q, false; want no version", tag, v)
			}
			return
		}
		if !isDigit(v[0]) || !strings.HasSuffix(tag, v) {
			t.Errorf("FromTag(%q) = %q, want the tag's version, starting with a digit", tag, v)
		}
		for _, c := range []byte(v) {
			if !isDigit(c) && !isLetter(c) && !strings.ContainsRune("._+-", rune(c)) {
				t.Errorf("FromTag(%q) = %q, which has %q", tag, v, c)
			}
		}
	})
}

func FuzzFromPackage(f *testing.F) {
	for _, s := range []string{"2:1.2.3-1.fc45", "1:2.8.0+dfsg-1ubuntu1", "", ":", "-", "1:-"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, v string) {
		for _, from := range []func(string) string{FromRPM, FromDeb, FromPacman} {
			if got := from(v); len(got) > len(v) || !strings.Contains(v, got) {
				t.Errorf("a package version %q became %q, want a part of it", v, got)
			}
		}
	})
}
