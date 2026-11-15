package release

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/yarkovaleksei/go-desktop-kit/updater"
)

// built — собранные пакеты под именами, которые дают задачи сборки Wails.
var builtFiles = map[string]map[string]string{
	"linux": {
		"demo.deb":             "deb-содержимое",
		"demo.rpm":             "rpm-содержимое",
		"demo.pkg.tar.zst":     "arch-содержимое",
		"Demo-x86_64.AppImage": "appimage-содержимое",
	},
	"darwin": {
		"demo.dmg": "dmg-содержимое",
	},
	"windows": {
		"demo-amd64-installer.exe": "nsis-содержимое",
		"demo.exe":                 "exe-содержимое",
	},
}

// source — какой собранный файл должен стать каким пакетом.
var source = map[updater.Format]string{
	updater.FormatDeb:      "demo.deb",
	updater.FormatRPM:      "demo.rpm",
	updater.FormatArch:     "demo.pkg.tar.zst",
	updater.FormatAppImage: "Demo-x86_64.AppImage",
	updater.FormatDMG:      "demo.dmg",
	updater.FormatNSIS:     "demo-amd64-installer.exe",
	updater.FormatExe:      "demo.exe",
}

// writeBuilt кладёт в каталог собранные пакеты системы и посторонние файлы.
func writeBuilt(t *testing.T, dir, goos string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range builtFiles[goos] {
		mode := os.FileMode(0o644)
		if strings.HasSuffix(name, ".AppImage") || strings.HasSuffix(name, ".exe") {
			mode = 0o755
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), mode); err != nil {
			t.Fatal(err)
		}
	}
	// Посторонние файлы и каталог с «пакетным» именем не мешают.
	for _, name := range []string{"demo", "build.log"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "Demo.app.dmg"), 0o755); err != nil {
		t.Fatal(err)
	}
}

func sum(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// checkCollected сверяет каталог выпуска с тем, что вычислено в тесте.
func checkCollected(t *testing.T, to, goos string, formats []updater.Format, assets []Collected) {
	t.Helper()
	naming := updater.Naming{App: "demo"}
	var wantNames []string
	var wantSums strings.Builder
	for _, f := range formats {
		name, _ := naming.Asset("1.2.3", f)
		wantNames = append(wantNames, name)
		body := builtFiles[goos][source[f]]
		fmt.Fprintf(&wantSums, "%s  %s\n", sum(body), name)

		got, err := os.ReadFile(filepath.Join(to, name))
		if err != nil || string(got) != body {
			t.Errorf("%s: %q, %v; ждали %q", name, got, err, body)
		}
		if runtime.GOOS != "windows" && (f == updater.FormatAppImage || f == updater.FormatExe || f == updater.FormatNSIS) {
			if info, err := os.Stat(filepath.Join(to, name)); err != nil || info.Mode().Perm()&0o111 == 0 {
				t.Errorf("%s: права исполнения потеряны: %v", name, info.Mode())
			}
		}
	}
	sumsName := naming.Sums(formats[0])
	wantNames = append(wantNames, sumsName)

	var gotNames []string
	for _, a := range assets {
		gotNames = append(gotNames, a.Name)
		data, err := os.ReadFile(filepath.Join(to, a.Name))
		if err != nil {
			t.Fatal(err)
		}
		if a.SHA256 != sum(string(data)) || a.Size != int64(len(data)) {
			t.Errorf("%s: в Collected сумма %s и размер %d не совпадают с файлом", a.Name, a.SHA256, a.Size)
		}
	}
	if !slices.Equal(gotNames, wantNames) {
		t.Errorf("записано %q, ждали %q", gotNames, wantNames)
	}
	sums, err := os.ReadFile(filepath.Join(to, sumsName))
	if err != nil {
		t.Fatal(err)
	}
	if string(sums) != wantSums.String() {
		t.Errorf("%s:\n%s\nждали:\n%s", sumsName, sums, wantSums.String())
	}
	// Файл сумм читается тем же разбором, которым его сверяет обновление.
	for _, name := range wantNames[:len(wantNames)-1] {
		if _, ok := updater.ParseSums(string(sums), name); !ok {
			t.Errorf("updater.ParseSums не нашёл %s", name)
		}
	}
}

// TestCollect: три системы, все семь форматов.
func TestCollect(t *testing.T) {
	for _, goos := range []string{"linux", "darwin", "windows"} {
		t.Run(goos, func(t *testing.T) {
			dir := t.TempDir()
			from, to := filepath.Join(dir, "bin"), filepath.Join(dir, "dist")
			writeBuilt(t, from, goos)
			o := CollectOptions{App: "demo", Version: "1.2.3", GOOS: goos, From: from, To: to}
			assets, err := Collect(o)
			if err != nil {
				t.Fatal(err)
			}
			checkCollected(t, to, goos, OSFormats(goos), assets)

			// Повторный запуск даёт тот же результат и не оставляет временных файлов.
			again, err := Collect(o)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(assets, again) {
				t.Errorf("повторный запуск: %v, первый: %v", again, assets)
			}
			checkCollected(t, to, goos, OSFormats(goos), again)
			entries, _ := os.ReadDir(to)
			if len(entries) != len(assets) {
				t.Errorf("в каталоге выпуска лишние файлы: %v", entries)
			}
		})
	}
}

// TestCollectInPlace: каталог выпуска совпадает с каталогом сборки.
func TestCollectInPlace(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "bin")
	writeBuilt(t, bin, "linux")
	o := CollectOptions{App: "demo", Version: "1.2.3", GOOS: "linux", From: bin, To: bin}
	first, err := Collect(o)
	if err != nil {
		t.Fatal(err)
	}
	// Рядом с исходными пакетами лежат переименованные: выбор не неоднозначен.
	second, err := Collect(o)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(first, second) {
		t.Errorf("второй запуск: %v, первый: %v", second, first)
	}
	// Исходные пакеты убраны, остались только переименованные.
	for _, f := range OSFormats("linux") {
		if err := os.Remove(filepath.Join(bin, source[f])); err != nil {
			t.Fatal(err)
		}
	}
	third, err := Collect(o)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(first, third) {
		t.Errorf("после удаления исходных: %v, первый: %v", third, first)
	}
	checkCollected(t, bin, "linux", OSFormats("linux"), third)
}

// TestCollectFormats: только часть форматов системы.
func TestCollectFormats(t *testing.T) {
	dir := t.TempDir()
	from, to := filepath.Join(dir, "bin"), filepath.Join(dir, "dist")
	writeBuilt(t, from, "linux")
	if err := os.Remove(filepath.Join(from, "Demo-x86_64.AppImage")); err != nil {
		t.Fatal(err)
	}
	formats := []updater.Format{updater.FormatRPM, updater.FormatDeb}
	assets, err := Collect(CollectOptions{App: "demo", Version: "1.2.3", GOOS: "linux", Formats: formats, From: from, To: to})
	if err != nil {
		t.Fatal(err)
	}
	checkCollected(t, to, "linux", formats, assets)
}

// TestCollectErrors: ошибки называют пакет и ничего не пишут.
func TestCollectErrors(t *testing.T) {
	tests := []struct {
		name  string
		edit  func(from string, o *CollectOptions)
		wants []string
	}{
		{
			name:  "нет пакета",
			edit:  func(from string, _ *CollectOptions) { os.Remove(filepath.Join(from, "demo.rpm")) },
			wants: []string{"пакет demo-1.2.3.x86_64.rpm не найден", "нет файла *.rpm"},
		},
		{
			name: "нет двух пакетов",
			edit: func(from string, _ *CollectOptions) {
				os.Remove(filepath.Join(from, "demo.rpm"))
				os.Remove(filepath.Join(from, "Demo-x86_64.AppImage"))
			},
			wants: []string{"пакет demo-1.2.3.x86_64.rpm не найден", "пакет demo-1.2.3-x86_64.AppImage не найден"},
		},
		{
			name: "два кандидата",
			edit: func(from string, _ *CollectOptions) {
				os.WriteFile(filepath.Join(from, "demo_0.9.0_amd64.deb"), []byte("старый"), 0o644)
			},
			wants: []string{"пакет demo_1.2.3_amd64.deb: в", "несколько подходящих файлов: demo.deb, demo_0.9.0_amd64.deb"},
		},
		{
			name:  "формат чужой системы",
			edit:  func(_ string, o *CollectOptions) { o.Formats = []updater.Format{updater.FormatDeb, updater.FormatDMG} },
			wants: []string{"формат dmg не относится к системе linux"},
		},
		{name: "версия с v", edit: func(_ string, o *CollectOptions) { o.Version = "v1.2.3" }, wants: []string{"без префикса v"}},
		{name: "версия с хвостом", edit: func(_ string, o *CollectOptions) { o.Version = "1.2.3-rc1" }, wants: []string{`версия "1.2.3-rc1"`}},
		{name: "имя приложения", edit: func(_ string, o *CollectOptions) { o.App = "Demo App" }, wants: []string{`имя приложения "Demo App"`}},
		{name: "система", edit: func(_ string, o *CollectOptions) { o.GOOS = "macos" }, wants: []string{`система "macos"`}},
		{name: "нет каталога сборки", edit: func(from string, _ *CollectOptions) { os.RemoveAll(from) }, wants: []string{"каталог собранных пакетов"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			from, to := filepath.Join(dir, "bin"), filepath.Join(dir, "dist")
			writeBuilt(t, from, "linux")
			o := CollectOptions{App: "demo", Version: "1.2.3", GOOS: "linux", From: from, To: to}
			tt.edit(from, &o)
			_, err := Collect(o)
			if err == nil {
				t.Fatal("ошибки нет")
			}
			for _, w := range tt.wants {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("в ошибке %q нет %q", err, w)
				}
			}
			if _, err := os.Stat(to); !os.IsNotExist(err) {
				t.Errorf("каталог выпуска создан при ошибке: %v", err)
			}
		})
	}
}

// TestBuilt: какие имена считаются собранным пакетом формата.
func TestBuilt(t *testing.T) {
	tests := []struct {
		name string
		want updater.Format // FormatNone — ни одного
	}{
		{"demo.deb", updater.FormatDeb},
		{"demo.rpm", updater.FormatRPM},
		{"demo.pkg.tar.zst", updater.FormatArch},
		{"demo.tar.zst", updater.FormatNone},
		{"Demo-x86_64.AppImage", updater.FormatAppImage},
		{"demo.appimage", updater.FormatAppImage},
		{"demo.dmg", updater.FormatDMG},
		{"demo-amd64-installer.exe", updater.FormatNSIS},
		{"demo-1.2.3-windows-amd64-setup.exe", updater.FormatNSIS},
		{"DEMO-INSTALLER.EXE", updater.FormatNSIS},
		{"demo.exe", updater.FormatExe},
		{"demo-1.2.3-windows-amd64.exe", updater.FormatExe},
		{"demo", updater.FormatNone},
		{"demo.zip", updater.FormatNone},
	}
	for _, tt := range tests {
		var got []updater.Format
		for _, f := range updater.Formats() {
			if built(f, tt.name) {
				got = append(got, f)
			}
		}
		want := []updater.Format{tt.want}
		if tt.want == updater.FormatNone {
			want = nil
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: %v, ждали %v", tt.name, got, want)
		}
	}
	// Имя из Naming каждого формата узнаётся как пакет этого формата.
	for _, f := range updater.Formats() {
		name, _ := updater.Naming{App: "demo"}.Asset("1.2.3", f)
		if !built(f, name) {
			t.Errorf("%s: имя %s не узнаётся", f, name)
		}
	}
}
