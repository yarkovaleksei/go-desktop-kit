// Package release собирает выпуск приложения для GitHub Releases: логика инструмента cmd/relkit.
//
// Имена вложений берутся только из [updater.Naming]: под ними пакеты
// выкладывает выпуск и их же ищет обновление в приложении. [Collect]
// находит собранные пакеты одной системы, копирует их под этими именами и
// пишет файл сумм; [Names] — полный состав выпуска.
package release

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/yarkovaleksei/go-desktop-kit/updater"
)

var (
	stableVersion = regexp.MustCompile(`^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)$`)
	appName       = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
)

// CheckVersion проверяет версию выпуска: X.Y.Z без «v» и хвостов.
func CheckVersion(v string) error {
	if strings.HasPrefix(v, "v") {
		return fmt.Errorf("версия %q: нужна X.Y.Z без префикса v", v)
	}
	if !stableVersion.MatchString(v) {
		return fmt.Errorf("версия %q: нужна X.Y.Z, например 0.3.0", v)
	}
	return nil
}

// CheckApp проверяет имя приложения в именах файлов: строчные латинские
// буквы, цифры и дефис между ними.
func CheckApp(app string) error {
	if !appName.MatchString(app) {
		return fmt.Errorf("имя приложения %q: нужны строчные латинские буквы, цифры и дефис", app)
	}
	return nil
}

// CheckGOOS проверяет систему: linux, darwin или windows.
func CheckGOOS(goos string) error {
	if len(OSFormats(goos)) == 0 {
		return fmt.Errorf("система %q: нужна linux, darwin или windows", goos)
	}
	return nil
}

// ParseFormats разбирает список форматов через запятую (deb,rpm,dmg).
// Пустая строка — nil; неизвестный формат и повтор — ошибка.
func ParseFormats(s string) ([]updater.Format, error) {
	if strings.TrimSpace(s) == "" {
		return nil, nil
	}
	known := updater.Formats()
	var out []updater.Format
	for _, part := range strings.Split(s, ",") {
		f := updater.Format(strings.TrimSpace(part))
		switch {
		case !slices.Contains(known, f):
			return nil, fmt.Errorf("формат %q неизвестен: допустимы %s", part, joinFormats(known))
		case slices.Contains(out, f):
			return nil, fmt.Errorf("формат %s указан дважды", f)
		}
		out = append(out, f)
	}
	return out, nil
}

// OSFormats — форматы системы goos в порядке выпуска; nil для неизвестной
// системы.
func OSFormats(goos string) []updater.Format {
	var out []updater.Format
	for _, f := range updater.Formats() {
		if f.GOOS() == goos {
			out = append(out, f)
		}
	}
	return out
}

// Names — полный состав выпуска версии version из пакетов formats (пусто —
// все форматы): пакеты и файлы сумм затронутых систем, как в
// [updater.Naming.All].
func Names(app, version string, formats []updater.Format) ([]string, error) {
	if err := CheckApp(app); err != nil {
		return nil, err
	}
	if err := CheckVersion(version); err != nil {
		return nil, err
	}
	if len(formats) == 0 {
		formats = updater.Formats()
	}
	return updater.Naming{App: app}.All(version, formats), nil
}

func joinFormats(fs []updater.Format) string {
	s := make([]string, len(fs))
	for i, f := range fs {
		s[i] = string(f)
	}
	return strings.Join(s, ", ")
}
