package release

import (
	"slices"
	"strings"
	"testing"

	"github.com/yarkovaleksei/go-desktop-kit/updater"
)

// TestNames: состав выпуска — ровно updater.Naming.All.
func TestNames(t *testing.T) {
	naming := updater.Naming{App: "demo"}
	sets := [][]updater.Format{
		nil,
		updater.Formats(),
		{updater.FormatDeb, updater.FormatRPM, updater.FormatArch, updater.FormatNSIS, updater.FormatDMG},
		{updater.FormatExe},
	}
	for _, formats := range sets {
		got, err := Names("demo", "1.2.3", formats)
		if err != nil {
			t.Fatal(err)
		}
		all := formats
		if all == nil {
			all = updater.Formats()
		}
		if want := naming.All("1.2.3", all); !slices.Equal(got, want) {
			t.Errorf("%v: %q, ждали %q", formats, got, want)
		}
	}
	if len(slices.DeleteFunc(mustNames(t), func(s string) bool { return strings.HasPrefix(s, "SHA256SUMS-") })) != 7 {
		t.Error("в полном выпуске не семь пакетов")
	}
	for _, bad := range [][2]string{{"", "1.2.3"}, {"demo", "1.2"}, {"demo", "v1.2.3"}, {"demo-", "1.2.3"}} {
		if _, err := Names(bad[0], bad[1], nil); err == nil {
			t.Errorf("Names(%q, %q) без ошибки", bad[0], bad[1])
		}
	}
}

func mustNames(t *testing.T) []string {
	t.Helper()
	names, err := Names("demo", "1.2.3", nil)
	if err != nil {
		t.Fatal(err)
	}
	return names
}

func TestParseFormats(t *testing.T) {
	tests := []struct {
		in   string
		want []updater.Format
		err  string
	}{
		{"", nil, ""},
		{"  ", nil, ""},
		{"deb", []updater.Format{updater.FormatDeb}, ""},
		{"dmg, deb ,exe", []updater.Format{updater.FormatDMG, updater.FormatDeb, updater.FormatExe}, ""},
		{"deb,snap", nil, `формат "snap" неизвестен: допустимы deb, rpm, arch, appimage, dmg, nsis, exe`},
		{"deb,,rpm", nil, `формат "" неизвестен`},
		{"deb,deb", nil, "формат deb указан дважды"},
	}
	for _, tt := range tests {
		got, err := ParseFormats(tt.in)
		switch {
		case tt.err != "" && (err == nil || !strings.Contains(err.Error(), tt.err)):
			t.Errorf("%q: ошибка %v, ждали %q", tt.in, err, tt.err)
		case tt.err == "" && err != nil:
			t.Errorf("%q: %v", tt.in, err)
		case !slices.Equal(got, tt.want):
			t.Errorf("%q: %v, ждали %v", tt.in, got, tt.want)
		}
	}
}

func TestOSFormats(t *testing.T) {
	want := map[string][]updater.Format{
		"linux":   {updater.FormatDeb, updater.FormatRPM, updater.FormatArch, updater.FormatAppImage},
		"darwin":  {updater.FormatDMG},
		"windows": {updater.FormatNSIS, updater.FormatExe},
		"macos":   nil,
		"":        nil,
	}
	for goos, w := range want {
		if got := OSFormats(goos); !slices.Equal(got, w) {
			t.Errorf("%q: %v, ждали %v", goos, got, w)
		}
	}
}

func TestCheckVersionAndApp(t *testing.T) {
	for _, v := range []string{"0.1.0", "1.2.3", "10.20.30"} {
		if err := CheckVersion(v); err != nil {
			t.Errorf("%s: %v", v, err)
		}
	}
	for _, v := range []string{"", "1.2", "01.2.3", "1.2.3-rc1", "v1.2.3", "1.2.3.4"} {
		if CheckVersion(v) == nil {
			t.Errorf("%q принята", v)
		}
	}
	for _, a := range []string{"demo", "desktop-app", "app2"} {
		if err := CheckApp(a); err != nil {
			t.Errorf("%s: %v", a, err)
		}
	}
	for _, a := range []string{"", "Demo", "demo app", "-demo", "demo--app", "demo_app"} {
		if CheckApp(a) == nil {
			t.Errorf("%q принято", a)
		}
	}
}
