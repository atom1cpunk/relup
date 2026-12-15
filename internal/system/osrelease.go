package system

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"os"
	"strings"
)

// osReleaseFiles returns the os-release files, in the order the
// os-release specification reads them.
func osReleaseFiles() []string { return []string{"/etc/os-release", "/usr/lib/os-release"} }

// OSRelease is what relup reads from os-release(5).
type OSRelease struct {
	ID        string   // "fedora", "debian", "ubuntu", "linuxmint", "arch"
	IDLike    []string // "ubuntu debian" on Mint
	VersionID string   // "45", "13", "24.04", "22.1"; none on Arch
	Codename  string   // VERSION_CODENAME: "trixie", "noble", "xia"
	// UbuntuCodename and DebianCodename name the release a derivative is
	// built on: Mint's Ubuntu LTS, LMDE's Debian (4d.3).
	UbuntuCodename string
	DebianCodename string
	PrettyName     string // for messages only; may hold anything
}

// ReadOSRelease reads the system's os-release file.
func ReadOSRelease() (OSRelease, error) {
	var errs []error
	for _, path := range osReleaseFiles() {
		data, err := os.ReadFile(path) //nolint:gosec // G304: the system's os-release files
		if err == nil {
			return ParseOSRelease(data), nil
		}
		errs = append(errs, err)
	}
	return OSRelease{}, fmt.Errorf("reading which system this is: %w", errors.Join(errs...))
}

// ParseOSRelease reads an os-release file: KEY=value lines, values
// optionally in single or double quotes, with backslash escapes inside
// double quotes. Lines it can't read are skipped, as the specification
// asks. IDs and codenames are kept only when they are plain lowercase names.
func ParseOSRelease(data []byte) OSRelease {
	fields := map[string]string{}
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || line[0] == '#' {
			continue
		}
		key, raw, ok := strings.Cut(line, "=")
		if !ok || !validKey(key) {
			continue
		}
		if v, ok := unquote(raw); ok {
			fields[key] = v
		}
	}
	name := func(key string) string {
		if v := fields[key]; validName(v) {
			return v
		}
		return ""
	}
	o := OSRelease{
		ID:             name("ID"),
		VersionID:      name("VERSION_ID"),
		Codename:       name("VERSION_CODENAME"),
		UbuntuCodename: name("UBUNTU_CODENAME"),
		DebianCodename: name("DEBIAN_CODENAME"),
		PrettyName:     fields["PRETTY_NAME"],
	}
	for id := range strings.FieldsSeq(fields["ID_LIKE"]) {
		if validName(id) {
			o.IDLike = append(o.IDLike, id)
		}
	}
	return o
}

func validKey(s string) bool {
	if s == "" {
		return false
	}
	for i := range len(s) {
		c := s[i]
		if (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '_' {
			return false
		}
	}
	return true
}

// validName reports whether s is an os-release identifier: the
// specification allows lowercase letters, digits, ".", "_" and "-".
func validName(s string) bool {
	if s == "" {
		return false
	}
	for i := range len(s) {
		c := s[i]
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '.' && c != '_' && c != '-' {
			return false
		}
	}
	return true
}

// unquote reads a value as the shell would for the forms os-release
// allows.
func unquote(raw string) (string, bool) {
	if raw == "" {
		return "", true
	}
	switch raw[0] {
	case '\'':
		if len(raw) < 2 || raw[len(raw)-1] != '\'' || strings.ContainsRune(raw[1:len(raw)-1], '\'') {
			return "", false
		}
		return raw[1 : len(raw)-1], true
	case '"':
		if len(raw) < 2 || raw[len(raw)-1] != '"' {
			return "", false
		}
		var b strings.Builder
		in := raw[1 : len(raw)-1]
		for i := 0; i < len(in); i++ {
			c := in[i]
			switch {
			case c == '\\' && i+1 < len(in) && strings.IndexByte("\"\\$`", in[i+1]) >= 0:
				i++
				b.WriteByte(in[i])
			case c == '"' || c == '\\' || c == '$' || c == '`':
				return "", false
			default:
				b.WriteByte(c)
			}
		}
		return b.String(), true
	default:
		if strings.ContainsAny(raw, " \t\"'\\$`") {
			return "", false
		}
		return raw, true
	}
}
