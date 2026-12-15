package main

import (
	"runtime/debug"
	"strings"
)

// buildVersion is the version relup was built as, read from Go's build
// information (GO-PLAN.md §8, 13e.9).
type buildVersion struct {
	// Version is the release's version without the leading "v"
	// ("0.5.0-alpha.1") for a release build, and the build information's
	// version as it is ("v0.4.2-0.20261215120000-abcdef123456+dirty",
	// "(devel)") for a development build.
	Version string
	// Release reports whether relup was built from an exact release tag.
	// Only a release build may update itself.
	Release bool
}

// String returns the version as relup's --version shows it.
func (v buildVersion) String() string {
	if v.Release {
		return v.Version
	}
	return "development build " + v.Version
}

// readBuildVersion returns the version stamped into the running binary.
func readBuildVersion() buildVersion {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return parseBuildVersion("")
	}
	return parseBuildVersion(info.Main.Version)
}

// parseBuildVersion interprets the main module's version from the build
// information. Go writes the exact tag ("v0.5.0-alpha.1") for a build made at
// a tagged commit with no local changes, a pseudo-version
// ("v0.5.0-alpha.1.0.20261215120000-abcdef123456") for any other commit,
// "+dirty" after either when files were changed, and "(devel)" when it had no
// version control information. Only the first is a release; anything relup
// doesn't recognise as one is a development build, which never updates
// itself.
func parseBuildVersion(s string) buildVersion {
	dev := buildVersion{Version: s}
	if s == "" {
		dev.Version = "(devel)"
	}
	rest, ok := strings.CutPrefix(s, "v")
	if !ok || !isReleaseVersion(rest) {
		return dev
	}
	return buildVersion{Version: rest, Release: true}
}

// isReleaseVersion reports whether s, without its "v", is a semantic version
// (https://semver.org) with no build metadata that isn't a Go pseudo-version.
func isReleaseVersion(s string) bool {
	core, pre, hasPre := strings.Cut(s, "-")
	nums := strings.Split(core, ".")
	if len(nums) != 3 {
		return false
	}
	for _, n := range nums {
		if !isNumericIdentifier(n) {
			return false
		}
	}
	if !hasPre {
		return true
	}
	ids := strings.Split(pre, ".")
	for _, id := range ids {
		if !isPrereleaseIdentifier(id) {
			return false
		}
	}
	return !isPseudoVersionSuffix(ids[len(ids)-1])
}

// isNumericIdentifier reports whether s is a number without leading zeros.
func isNumericIdentifier(s string) bool {
	if s == "" || (len(s) > 1 && s[0] == '0') {
		return false
	}
	return allBytes(s, isDigit)
}

// isPrereleaseIdentifier reports whether s is a valid pre-release identifier:
// letters, digits and hyphens, and no leading zeros when it is a number.
func isPrereleaseIdentifier(s string) bool {
	if s == "" || !allBytes(s, func(c byte) bool {
		return isDigit(c) || c == '-' || ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z')
	}) {
		return false
	}
	return !allBytes(s, isDigit) || isNumericIdentifier(s)
}

// isPseudoVersionSuffix reports whether id, the last pre-release identifier,
// is the "yyyymmddhhmmss-abcdefabcdef" that ends every Go pseudo-version: a
// commit's time and the first 12 characters of its hash.
func isPseudoVersionSuffix(id string) bool {
	date, hash, ok := strings.Cut(id, "-")
	return ok && len(date) == 14 && allBytes(date, isDigit) &&
		len(hash) == 12 && allBytes(hash, isLowerHex)
}

func isDigit(c byte) bool { return '0' <= c && c <= '9' }

func isLowerHex(c byte) bool { return isDigit(c) || ('a' <= c && c <= 'f') }

// allBytes reports whether every byte of s satisfies f.
func allBytes(s string, f func(byte) bool) bool {
	for i := range len(s) {
		if !f(s[i]) {
			return false
		}
	}
	return true
}
