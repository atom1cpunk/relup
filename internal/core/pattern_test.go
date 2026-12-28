package core

import "testing"

// TestInsidePath checks that a program's path in an archive reads the same for
// two versions, and that a digit elsewhere in it isn't taken for the version.
func TestInsidePath(t *testing.T) {
	for _, tt := range []struct{ path, version, want string }{
		{"client/tool", "1.0", "client/tool"},
		{"suite-1.0/client/tool", "1.0", "suite-{version}/client/tool"},
		{"suite-v1.0-linux/tool", "1.0", "suite-v{version}-linux/tool"},
		{"suite_v1.0/tool", "1.0", "suite_v{version}/tool"},
		{"v1.0/tool", "1.0", "v{version}/tool"},
		{"1.0/1.0/tool-1.0", "1.0", "{version}/{version}/tool-{version}"},
		{"tool-1.0.sh", "1.0", "tool-{version}.sh"},
		{"tool-1.0.1/x", "1.0", "tool-1.0.1/x"},
		{"x11/mp3-tool", "1", "x11/mp3-tool"},
		{"x86_64/tool-3", "3", "x86_64/tool-{version}"},
		{"app-1.0_rc1/tool", "1.0-rc1", "app-{version}/tool"},
		{"tool", "", "tool"},
	} {
		if got := insidePath(tt.path, tt.version); got != tt.want {
			t.Errorf("insidePath(%q, %q) = %q, want %q", tt.path, tt.version, got, tt.want)
		}
	}
}
