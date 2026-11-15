package release

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/yarkovaleksei/go-desktop-kit/atomicfile"
	"github.com/yarkovaleksei/go-desktop-kit/updater"
)

// CollectOptions — что собрать в выпуск.
type CollectOptions struct {
	App     string           // имя приложения в именах файлов
	Version string           // X.Y.Z без «v»
	GOOS    string           // linux, darwin или windows
	Formats []updater.Format // пусто — все форматы системы
	From    string           // каталог с собранными пакетами (bin)
	To      string           // каталог выпуска (dist); может совпадать с From
}

// Collected — файл выпуска, записанный Collect.
type Collected struct {
	Name   string // имя файла в каталоге To
	SHA256 string // строчными буквами
	Size   int64
}

// Collect находит в From собранный пакет каждого формата, копирует его в To
// под именем из updater.Naming и пишет туда файл сумм системы в формате
// sha256sum. Возвращает пакеты в порядке форматов, затем файл сумм.
//
// Пакет формата узнаётся по имени файла в From (без подкаталогов):
//
//	deb       *.deb
//	rpm       *.rpm
//	arch      *.pkg.tar.zst
//	appimage  *.AppImage
//	dmg       *.dmg
//	nsis      *-installer.exe, *-setup.exe
//	exe       прочие *.exe
//
// Подходящих файлов должно быть ровно по одному; файл, уже носящий имя из
// Naming, при этом не мешает. Пока не найдены все пакеты, ничего не пишется.
// Запись атомарная, поэтому повторный запуск, в том числе с To = From,
// даёт тот же результат. Прочие файлы в To не трогаются.
func Collect(o CollectOptions) ([]Collected, error) {
	if err := CheckApp(o.App); err != nil {
		return nil, err
	}
	if err := CheckVersion(o.Version); err != nil {
		return nil, err
	}
	if err := CheckGOOS(o.GOOS); err != nil {
		return nil, err
	}
	formats := o.Formats
	if len(formats) == 0 {
		formats = OSFormats(o.GOOS)
	}
	for _, f := range formats {
		if f.GOOS() != o.GOOS {
			return nil, fmt.Errorf("формат %s не относится к системе %s", f, o.GOOS)
		}
	}

	entries, err := os.ReadDir(o.From)
	if err != nil {
		return nil, fmt.Errorf("каталог собранных пакетов: %w", err)
	}
	var files []string
	for _, e := range entries {
		if info, err := os.Stat(filepath.Join(o.From, e.Name())); err == nil && info.Mode().IsRegular() {
			files = append(files, e.Name())
		}
	}

	naming := updater.Naming{App: o.App}
	type job struct{ src, name string }
	var jobs []job
	var errs []error
	for _, f := range formats {
		name, _ := naming.Asset(o.Version, f)
		var found []string
		for _, file := range files {
			if built(f, file) {
				found = append(found, file)
			}
		}
		if len(found) > 1 {
			found = slices.DeleteFunc(found, func(s string) bool { return s == name })
		}
		switch len(found) {
		case 0:
			errs = append(errs, fmt.Errorf("пакет %s не найден: в %s нет файла %s", name, o.From, patterns[f]))
		case 1:
			jobs = append(jobs, job{filepath.Join(o.From, found[0]), name})
		default:
			errs = append(errs, fmt.Errorf("пакет %s: в %s несколько подходящих файлов: %s", name, o.From, strings.Join(found, ", ")))
		}
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}

	if err := os.MkdirAll(o.To, 0o755); err != nil {
		return nil, err
	}
	var assets []Collected
	var sums strings.Builder
	for _, j := range jobs {
		a, err := copyAsset(j.src, filepath.Join(o.To, j.name))
		if err != nil {
			return nil, fmt.Errorf("пакет %s: %w", j.name, err)
		}
		a.Name = j.name
		assets = append(assets, a)
		fmt.Fprintf(&sums, "%s  %s\n", a.SHA256, a.Name)
	}
	sumsName := naming.Sums(formats[0])
	data := []byte(sums.String())
	if err := atomicfile.WriteFile(filepath.Join(o.To, sumsName), data, 0o644); err != nil {
		return nil, fmt.Errorf("файл сумм %s: %w", sumsName, err)
	}
	h := sha256.Sum256(data)
	assets = append(assets, Collected{Name: sumsName, SHA256: hex.EncodeToString(h[:]), Size: int64(len(data))})
	return assets, nil
}

// patterns — описание имён собранных пакетов для сообщений об ошибке.
var patterns = map[updater.Format]string{
	updater.FormatDeb:      "*.deb",
	updater.FormatRPM:      "*.rpm",
	updater.FormatArch:     "*.pkg.tar.zst",
	updater.FormatAppImage: "*.AppImage",
	updater.FormatDMG:      "*.dmg",
	updater.FormatNSIS:     "*-installer.exe или *-setup.exe",
	updater.FormatExe:      "*.exe (не установщик)",
}

// built сообщает, похож ли файл name на собранный пакет формата f.
func built(f updater.Format, name string) bool {
	lower := strings.ToLower(name)
	installer := strings.HasSuffix(lower, "-installer.exe") || strings.HasSuffix(lower, "-setup.exe")
	switch f {
	case updater.FormatDeb:
		return strings.HasSuffix(lower, ".deb")
	case updater.FormatRPM:
		return strings.HasSuffix(lower, ".rpm")
	case updater.FormatArch:
		return strings.HasSuffix(lower, ".pkg.tar.zst")
	case updater.FormatAppImage:
		return strings.HasSuffix(lower, ".appimage")
	case updater.FormatDMG:
		return strings.HasSuffix(lower, ".dmg")
	case updater.FormatNSIS:
		return installer
	case updater.FormatExe:
		return strings.HasSuffix(lower, ".exe") && !installer
	}
	return false
}

// copyAsset копирует src в dst через временный файл рядом с dst и считает
// SHA-256. Права исполнения источника сохраняются. src и dst могут быть
// одним файлом: копия заменяет его тем же содержимым. Источник закрывается
// до замены: Windows не даёт переименовать файл поверх открытого.
func copyAsset(src, dst string) (Collected, error) {
	in, err := os.Open(src)
	if err != nil {
		return Collected{}, err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return Collected{}, err
	}
	h := sha256.New()
	tmp, err := os.CreateTemp(filepath.Dir(dst), "."+filepath.Base(dst)+".*.part")
	if err != nil {
		return Collected{}, err
	}
	defer os.Remove(tmp.Name()) // после переименования удалять нечего
	n, err := io.Copy(io.MultiWriter(tmp, h), in)
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if cerr := in.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmp.Name(), info.Mode().Perm()|0o644)
	}
	if err == nil {
		err = os.Rename(tmp.Name(), dst)
	}
	if err != nil {
		return Collected{}, err
	}
	return Collected{SHA256: hex.EncodeToString(h.Sum(nil)), Size: n}, nil
}
