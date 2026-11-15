package updater

import (
	"errors"
	"io/fs"
	"slices"
	"testing"
)

func TestNamingAsset(t *testing.T) {
	n := Naming{App: "demo"}
	for _, tt := range []struct {
		format  Format
		asset   string
		sums    string
		install Install
		command string
	}{
		{FormatDeb, "demo_1.2.3_amd64.deb", "SHA256SUMS-linux.txt", InstallCommand, "sudo apt install"},
		{FormatRPM, "demo-1.2.3.x86_64.rpm", "SHA256SUMS-linux.txt", InstallCommand, "sudo dnf install"},
		{FormatArch, "demo-1.2.3-x86_64.pkg.tar.zst", "SHA256SUMS-linux.txt", InstallCommand, "sudo pacman -U"},
		{FormatAppImage, "demo-1.2.3-x86_64.AppImage", "SHA256SUMS-linux.txt", InstallReplace, ""},
		{FormatDMG, "demo-1.2.3-macos-universal.dmg", "SHA256SUMS-macos.txt", InstallOpen, ""},
		{FormatNSIS, "demo-1.2.3-windows-amd64-setup.exe", "SHA256SUMS-windows.txt", InstallRun, ""},
		{FormatExe, "demo-1.2.3-windows-amd64.exe", "SHA256SUMS-windows.txt", InstallReveal, ""},
	} {
		t.Run(string(tt.format), func(t *testing.T) {
			if got, ok := n.Asset("1.2.3", tt.format); !ok || got != tt.asset {
				t.Errorf("Asset: %q %v, ждали %q", got, ok, tt.asset)
			}
			if got := n.Sums(tt.format); got != tt.sums {
				t.Errorf("Sums: %q, ждали %q", got, tt.sums)
			}
			if how, cmd := tt.format.install(); how != tt.install || cmd != tt.command {
				t.Errorf("install: %q %q, ждали %q %q", how, cmd, tt.install, tt.command)
			}
		})
	}
	if len(formats) != 7 {
		t.Errorf("форматов %d, а по D-023 их семь", len(formats))
	}
}

func TestNamingAssetRejects(t *testing.T) {
	for _, tt := range []struct {
		name   string
		naming Naming
		format Format
	}{
		{"без формата", Naming{App: "demo"}, FormatNone},
		{"неизвестный формат", Naming{App: "demo"}, Format("snap")},
		{"без имени приложения", Naming{}, FormatDeb},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got, ok := tt.naming.Asset("1.2.3", tt.format); ok || got != "" {
				t.Errorf("Asset: %q %v", got, ok)
			}
			if tt.format != FormatDeb && tt.naming.Sums(tt.format) != "" {
				t.Errorf("Sums: %q", tt.naming.Sums(tt.format))
			}
			if how, _ := tt.format.install(); tt.format != FormatDeb && how != "" {
				t.Errorf("install: %q", how)
			}
		})
	}
}

func TestNamingMarker(t *testing.T) {
	if got := (Naming{App: "demo"}).Marker(); got != "/usr/share/demo/package-format" {
		t.Errorf("Marker: %q", got)
	}
}

func TestNamingAll(t *testing.T) {
	n := Naming{App: "demo"}
	for _, tt := range []struct {
		name    string
		formats []Format
		want    []string
	}{
		{"полный выпуск", formats, []string{
			"demo_1.0.0_amd64.deb", "demo-1.0.0.x86_64.rpm", "demo-1.0.0-x86_64.pkg.tar.zst", "demo-1.0.0-x86_64.AppImage",
			"demo-1.0.0-macos-universal.dmg", "demo-1.0.0-windows-amd64-setup.exe", "demo-1.0.0-windows-amd64.exe",
			"SHA256SUMS-linux.txt", "SHA256SUMS-macos.txt", "SHA256SUMS-windows.txt",
		}},
		{"суммы в порядке систем", []Format{FormatExe, FormatDeb}, []string{
			"demo-1.0.0-windows-amd64.exe", "demo_1.0.0_amd64.deb", "SHA256SUMS-linux.txt", "SHA256SUMS-windows.txt",
		}},
		{"повторы и неизвестные пропускаются", []Format{FormatDMG, FormatNone, "snap", FormatDMG}, []string{
			"demo-1.0.0-macos-universal.dmg", "SHA256SUMS-macos.txt",
		}},
		{"пусто", nil, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := n.All("1.0.0", tt.formats); !slices.Equal(got, tt.want) {
				t.Errorf("All:\n%q\nждали\n%q", got, tt.want)
			}
		})
	}
}

func TestDetectFormat(t *testing.T) {
	const usr = "/usr/bin/demo"
	const image = "/home/u/Demo.AppImage"
	n := Naming{App: "demo"}
	for _, tt := range []struct {
		name     string
		built    string
		goos     string
		exe      string
		appImage string
		marker   string // содержимое метки; "-" — файла нет
		want     Format
	}{
		{"dmg вшит", "dmg", "darwin", "/Applications/Demo.app/Contents/MacOS/demo", "", "-", FormatDMG},
		{"nsis вшит", "nsis", "windows", `C:\Program Files\Demo\demo.exe`, "", "-", FormatNSIS},
		{"exe вшит", "exe", "windows", `C:\Tools\demo.exe`, "", "-", FormatExe},
		{"deb вшит", "deb", "linux", "/opt/demo/demo", "", "-", FormatDeb},
		{"вшитая метка важнее файла", "rpm", "linux", usr, "", "deb", FormatRPM},
		{"вшитая метка чужой ОС", "dmg", "linux", usr, "", "deb", FormatNone},
		{"nsis на Linux", "nsis", "linux", "/x/demo", "", "-", FormatNone},
		{"deb на Windows", "deb", "windows", `C:\x\demo.exe`, "", "-", FormatNone},
		{"неизвестная вшитая метка", "snap", "linux", usr, "", "deb", FormatNone},
		{"appimage вшит и APPIMAGE задан", "appimage", "linux", "/tmp/.mount_demo/usr/bin/demo", image, "-", FormatAppImage},
		{"appimage вшит без APPIMAGE", "appimage", "linux", "/tmp/demo/usr/bin/demo", "", "-", FormatNone},
		{"APPIMAGE без метки", "", "linux", "/home/u/src/demo/bin/demo", image, "-", FormatNone},
		{"APPIMAGE чужого файла у пакета", "", "linux", usr, image, "deb", FormatDeb},
		{"deb по метке", "", "linux", usr, "", "deb\n", FormatDeb},
		{"rpm по метке", "", "linux", usr, "", "rpm", FormatRPM},
		{"arch по метке", "", "linux", usr, "", " arch\r\n", FormatArch},
		{"метка appimage в файле", "", "linux", usr, image, "appimage", FormatNone},
		{"чужая метка в файле", "", "linux", usr, "", "dmg", FormatNone},
		{"неизвестная метка в файле", "", "linux", usr, "", "snap", FormatNone},
		{"пустая метка", "", "linux", usr, "", "", FormatNone},
		{"метки нет", "", "linux", usr, "", "-", FormatNone},
		{"из исходников рядом с пакетом", "", "linux", "/home/u/src/demo/bin/demo", "", "deb", FormatNone},
		{"чужой бинарь в /usr/bin", "", "linux", "/usr/bin/other", "", "deb", FormatNone},
		{"метка файла не на Linux", "", "darwin", usr, "", "deb", FormatNone},
	} {
		t.Run(tt.name, func(t *testing.T) {
			read := func(path string) ([]byte, error) {
				if path != n.Marker() {
					t.Errorf("читается %q вместо метки", path)
				}
				if tt.marker == "-" {
					return nil, fs.ErrNotExist
				}
				return []byte(tt.marker), nil
			}
			if got := n.DetectFormat(tt.built, tt.goos, tt.exe, tt.appImage, read); got != tt.want {
				t.Errorf("формат %q, ждали %q", got, tt.want)
			}
		})
	}
	t.Run("без имени приложения", func(t *testing.T) {
		read := func(string) ([]byte, error) { return nil, errors.New("не должна вызываться") }
		if got := (Naming{}).DetectFormat("dmg", "darwin", "/x", "", read); got != FormatNone {
			t.Errorf("формат %q", got)
		}
	})
}

func TestFormatGOOS(t *testing.T) {
	want := map[Format]string{
		FormatDeb: "linux", FormatRPM: "linux", FormatArch: "linux", FormatAppImage: "linux",
		FormatDMG: "darwin", FormatNSIS: "windows", FormatExe: "windows",
		FormatNone: "", Format("snap"): "",
	}
	for f, goos := range want {
		if got := f.GOOS(); got != goos {
			t.Errorf("%q.GOOS() = %q, ждали %q", f, got, goos)
		}
	}
	all := Formats()
	if !slices.Equal(all, formats) {
		t.Errorf("Formats() = %v", all)
	}
	all[0] = FormatNone
	if Formats()[0] != FormatDeb {
		t.Error("Formats() отдаёт внутренний срез: правка вызывающего меняет список")
	}
}
