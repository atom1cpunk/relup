package main

import (
	"strings"
	"testing"
)

func TestParseBuildVersion(t *testing.T) {
	tests := []struct {
		in   string
		want buildVersion
	}{
		// Built from an exact tag: a release.
		{"v0.5.0", buildVersion{"0.5.0", true}},
		{"v0.5.0-alpha.1", buildVersion{"0.5.0-alpha.1", true}},
		{"v0.5.0-beta.12", buildVersion{"0.5.0-beta.12", true}},
		{"v1.20.300", buildVersion{"1.20.300", true}},
		{"v0.5.1-rc-1", buildVersion{"0.5.1-rc-1", true}},

		// Go's pseudo-versions: a commit after (or without) a tag.
		{"v0.0.0-20261215120000-abcdef123456", buildVersion{"v0.0.0-20261215120000-abcdef123456", false}},
		{"v0.4.2-0.20261215120000-abcdef123456", buildVersion{"v0.4.2-0.20261215120000-abcdef123456", false}},
		{"v0.5.0-alpha.1.0.20261215120000-abcdef123456", buildVersion{"v0.5.0-alpha.1.0.20261215120000-abcdef123456", false}},

		// Changed files.
		{"v0.5.0+dirty", buildVersion{"v0.5.0+dirty", false}},
		{"v0.5.0-alpha.1+dirty", buildVersion{"v0.5.0-alpha.1+dirty", false}},
		{"v0.4.2-0.20261215120000-abcdef123456+dirty", buildVersion{"v0.4.2-0.20261215120000-abcdef123456+dirty", false}},

		// No version control information.
		{"(devel)", buildVersion{"(devel)", false}},
		{"", buildVersion{"(devel)", false}},

		// Anything else is never taken for a release.
		{"0.5.0", buildVersion{"0.5.0", false}},
		{"v0.5", buildVersion{"v0.5", false}},
		{"v0.5.0.1", buildVersion{"v0.5.0.1", false}},
		{"v00.5.0", buildVersion{"v00.5.0", false}},
		{"v0.05.0", buildVersion{"v0.05.0", false}},
		{"v0.5.0-", buildVersion{"v0.5.0-", false}},
		{"v0.5.0-alpha..1", buildVersion{"v0.5.0-alpha..1", false}},
		{"v0.5.0-alpha.01", buildVersion{"v0.5.0-alpha.01", false}},
		{"v0.5.0-alpha_1", buildVersion{"v0.5.0-alpha_1", false}},
		{"v0.5.0+incompatible", buildVersion{"v0.5.0+incompatible", false}},
		{"v1.0.0-20261215120000-abcdef123456", buildVersion{"v1.0.0-20261215120000-abcdef123456", false}},
		{"V0.5.0", buildVersion{"V0.5.0", false}},
		{"v0.5.0 ", buildVersion{"v0.5.0 ", false}},
		{"v-1.5.0", buildVersion{"v-1.5.0", false}},
	}
	for _, tt := range tests {
		if got := parseBuildVersion(tt.in); got != tt.want {
			t.Errorf("parseBuildVersion(%q) = %+v, want %+v", tt.in, got, tt.want)
		}
	}
}

func TestBuildVersionString(t *testing.T) {
	tests := []struct {
		in   buildVersion
		want string
	}{
		{buildVersion{"0.5.0-alpha.1", true}, "0.5.0-alpha.1"},
		{buildVersion{"v0.5.0+dirty", false}, "development build v0.5.0+dirty"},
		{buildVersion{"(devel)", false}, "development build (devel)"},
	}
	for _, tt := range tests {
		if got := tt.in.String(); got != tt.want {
			t.Errorf("%+v.String() = %q, want %q", tt.in, got, tt.want)
		}
	}
}

// FuzzParseBuildVersion checks that a release is only ever a plain version:
// its "v" restored gives the input back, and it has no build metadata and no
// pseudo-version's commit time.
func FuzzParseBuildVersion(f *testing.F) {
	for _, s := range []string{
		"v0.5.0", "v0.5.0-alpha.1", "v0.4.2-0.20261215120000-abcdef123456",
		"v0.5.0+dirty", "(devel)", "", "v1.0.0-20261215120000-abcdef123456",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		got := parseBuildVersion(s)
		if !got.Release {
			if got.Version == "" {
				t.Errorf("parseBuildVersion(%q) = %+v, want a non-empty version", s, got)
			}
			return
		}
		if "v"+got.Version != s {
			t.Errorf("parseBuildVersion(%q) = %+v, want the input without its v", s, got)
		}
		if strings.Contains(s, "+") {
			t.Errorf("parseBuildVersion(%q) = %+v, want a development build (build metadata)", s, got)
		}
		_, pre, _ := strings.Cut(got.Version, "-")
		ids := strings.Split(pre, ".")
		if isPseudoVersionSuffix(ids[len(ids)-1]) {
			t.Errorf("parseBuildVersion(%q) = %+v, want a development build (pseudo-version)", s, got)
		}
	})
}
