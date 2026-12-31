package core

import (
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestChoosePacked(t *testing.T) {
	for _, tt := range []struct {
		name  string
		files []string
		want  FileChoice
	}{
		{"restic", []string{"restic-0.20.0.tar.gz", "restic_0.20.0_darwin_amd64.bz2", "restic_0.20.0_linux_386.bz2", "restic_0.20.0_linux_amd64.bz2", "restic_0.20.0_linux_arm64.bz2", "restic_0.20.0_windows_amd64.zip"}, FileChoice{File: "restic_0.20.0_linux_amd64.bz2", Kind: Packed}},
		{"anything else first", []string{"tool-linux-amd64.gz", "tool-linux-amd64.zip"}, FileChoice{File: "tool-linux-amd64.zip", Kind: Archive}},
		{"both compressions", []string{"tool-linux-amd64.bz2", "tool-linux-amd64.gz"}, FileChoice{File: "tool-linux-amd64.gz", Kind: Packed}},
		{"not named for Linux", []string{"tool-manual.gz", "tool-amd64.gz"}, FileChoice{}},
		{"not a program inside", []string{"tool-linux-amd64.sha256.gz", "tool-linux-amd64.json.gz", "tool-linux-amd64.exe.gz", "tool-linux-amd64.appimage.gz"}, FileChoice{}},
	} {
		if diff := cmp.Diff(tt.want, ChooseFile(tt.files, "0.20.0", fedora45, FileOptions{})); diff != "" {
			t.Errorf("%s: ChooseFile() (-want +got):\n%s", tt.name, diff)
		}
	}
	if got := NameInFile("restic_0.20.0_linux_amd64.bz2", "restic"); got != "restic" {
		t.Errorf("NameInFile() = %q, want restic", got)
	}
}
