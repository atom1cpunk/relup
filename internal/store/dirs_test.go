package store

import (
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestXDGDirs(t *testing.T) {
	defaults := Dirs{
		Config:   "/home/u/.config/relup",
		State:    "/home/u/.local/state/relup",
		Cache:    "/home/u/.cache/relup",
		Data:     "/home/u/.local/share/relup",
		Bin:      "/home/u/.local/bin",
		DataHome: "/home/u/.local/share",
	}
	tests := []struct {
		name string
		env  map[string]string
		want Dirs
	}{
		{"nothing set", nil, defaults},
		{
			"all set",
			map[string]string{
				"XDG_CONFIG_HOME": "/x/config",
				"XDG_STATE_HOME":  "/x/state",
				"XDG_CACHE_HOME":  "/x/cache",
				"XDG_DATA_HOME":   "/x/data",
			},
			Dirs{Config: "/x/config/relup", State: "/x/state/relup", Cache: "/x/cache/relup", Data: "/x/data/relup", Bin: defaults.Bin, DataHome: "/x/data"},
		},
		{
			"relative paths are ignored",
			map[string]string{
				"XDG_CONFIG_HOME": "config",
				"XDG_STATE_HOME":  "./state",
				"XDG_CACHE_HOME":  "../cache",
				"XDG_DATA_HOME":   "~/data",
			},
			defaults,
		},
		{
			"empty values are ignored",
			map[string]string{"XDG_CONFIG_HOME": "", "XDG_DATA_HOME": ""},
			defaults,
		},
		{
			"paths are cleaned",
			map[string]string{"XDG_CONFIG_HOME": "/x//config/", "XDG_DATA_HOME": "/x/data/../share"},
			Dirs{Config: "/x/config/relup", State: defaults.State, Cache: defaults.Cache, Data: "/x/share/relup", Bin: defaults.Bin, DataHome: "/x/share"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := XDGDirs(func(k string) string { return tt.env[k] }, "/home/u", "relup")
			if err != nil {
				t.Fatalf("XDGDirs() returned error %v", err)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("XDGDirs() differs (-want +got):\n%s", diff)
			}
		})
	}
}

func TestXDGDirsName(t *testing.T) {
	got, err := XDGDirs(func(string) string { return "" }, "/home/u", "other")
	if err != nil {
		t.Fatal(err)
	}
	if want := "/home/u/.config/other"; got.Config != want {
		t.Errorf("XDGDirs(name other).Config = %q, want %q", got.Config, want)
	}
	if want := "/home/u/.local/state/other/lock"; got.LockFile() != want {
		t.Errorf("LockFile() = %q, want %q", got.LockFile(), want)
	}
	if want := "/home/u/.cache/other/tmp"; got.TempRoot() != want {
		t.Errorf("TempRoot() = %q, want %q", got.TempRoot(), want)
	}
}

func TestXDGDirsNoHome(t *testing.T) {
	for _, home := range []string{"", "home/u"} {
		if _, err := XDGDirs(func(string) string { return "/x" }, home, "relup"); err == nil {
			t.Errorf("XDGDirs(home %q) succeeded, want an error", home)
		}
	}
}
