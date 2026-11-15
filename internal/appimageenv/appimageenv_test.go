package appimageenv

import (
	"slices"
	"testing"
)

func TestClean(t *testing.T) {
	const appdir = "/tmp/.mount_AppXYZ"
	tests := []struct {
		name string
		env  []string
		want []string
	}{
		{
			name: "вне AppImage окружение не меняется",
			env:  []string{"PATH=/usr/bin:/bin", "GTK_THEME=Adwaita", "HOME=/home/u"},
			want: []string{"PATH=/usr/bin:/bin", "GTK_THEME=Adwaita", "HOME=/home/u"},
		},
		{
			name: "в AppImage убираются переменные и каталоги APPDIR",
			env: []string{
				"APPDIR=" + appdir, "APPIMAGE=/home/u/App.AppImage", "ARGV0=App", "OWD=/home/u",
				"PATH=" + appdir + "/usr/bin:/usr/bin:" + appdir + ":/bin",
				"LD_LIBRARY_PATH=" + appdir + "/usr/lib",
				"XDG_DATA_DIRS=" + appdir + "/usr/share/:/usr/share",
				"GTK_PATH=" + appdir + "/usr/lib/gtk-3.0",
				"PATHX=" + appdir + "/keep",
				"HOME=/home/u",
			},
			want: []string{"PATH=/usr/bin:/bin", "XDG_DATA_DIRS=/usr/share", "PATHX=" + appdir + "/keep", "HOME=/home/u"},
		},
		{
			name: "каталог с тем же префиксом, но вне APPDIR, остаётся",
			env:  []string{"APPDIR=" + appdir, "PATH=" + appdir + "-other/bin:/bin"},
			want: []string{"PATH=" + appdir + "-other/bin:/bin"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Clean(tt.env); !slices.Equal(got, tt.want) {
				t.Fatalf("\n получено %q\nожидалось %q", got, tt.want)
			}
		})
	}
}
