// Package autostart включает запуск приложения при входе в систему на Linux по спецификации XDG.
//
// Автозапуск — файл <configDir>/autostart/<slug>.desktop. Файл с Hidden=true
// или X-GNOME-Autostart-enabled=false считается выключенным: так запись
// отключают сам пользователь и настройки GNOME. Выключение удаляет файл.
// Запись атомарная (atomicfile).
//
// На macOS и Windows автозапуск делает Wails; общий интерфейс собирает
// wailsx.Autostart. Сам пакет работает с файлами и компилируется на всех ОС.
package autostart

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/yarkovaleksei/go-desktop-kit/atomicfile"
)

// Права файла автозапуска и каталога autostart, если его приходится создать.
const (
	filePerm = 0o644
	dirPerm  = 0o755
)

// Entry — содержимое записи автозапуска.
type Entry struct {
	Slug    string   // имя файла без .desktop, например "desktop-app"
	Name    string   // название приложения
	Comment string   // описание, необязательно
	Icon    string   // имя иконки в теме или абсолютный путь, необязательно
	Exec    string   // путь к исполняемому файлу (см. Executable)
	Args    []string // аргументы запуска, например "--hidden"
}

// Manager включает и выключает автозапуск.
type Manager interface {
	Enabled() (bool, error)
	SetEnabled(on bool) error
}

// XDG возвращает Manager для файла <configDir>/autostart/<slug>.desktop.
// configDir — каталог настроек пользователя: $XDG_CONFIG_HOME или ~/.config
// (os.UserConfigDir на Linux).
func XDG(configDir string, e Entry) Manager {
	return &xdg{path: filepath.Join(configDir, "autostart", e.Slug+".desktop"), entry: e}
}

type xdg struct {
	path  string
	entry Entry
}

// Enabled сообщает, что файл есть и не отключён.
func (x *xdg) Enabled() (bool, error) {
	data, err := os.ReadFile(x.path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("autostart: чтение %s: %w", x.path, err)
	}
	return !disabled(data), nil
}

// SetEnabled записывает файл автозапуска или удаляет его.
func (x *xdg) SetEnabled(on bool) error {
	if !on {
		if err := os.Remove(x.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("autostart: удаление %s: %w", x.path, err)
		}
		return nil
	}
	data, err := Render(x.entry)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(x.path), dirPerm); err != nil {
		return fmt.Errorf("autostart: каталог %s: %w", filepath.Dir(x.path), err)
	}
	return atomicfile.WriteFile(x.path, data, filePerm)
}

// Render возвращает содержимое файла .desktop для записи e.
func Render(e Entry) ([]byte, error) {
	if e.Slug == "" || strings.ContainsAny(e.Slug, `/\`) || e.Slug == "." || e.Slug == ".." {
		return nil, fmt.Errorf("autostart: недопустимое имя файла %q", e.Slug)
	}
	if e.Name == "" {
		return nil, errors.New("autostart: пустое название приложения")
	}
	if e.Exec == "" {
		return nil, errors.New("autostart: пустой путь к исполняемому файлу")
	}
	var b bytes.Buffer
	b.WriteString("[Desktop Entry]\nType=Application\n")
	fmt.Fprintf(&b, "Name=%s\n", escapeValue(e.Name))
	if e.Comment != "" {
		fmt.Fprintf(&b, "Comment=%s\n", escapeValue(e.Comment))
	}
	fmt.Fprintf(&b, "Exec=%s\n", ExecLine(e.Exec, e.Args...))
	if e.Icon != "" {
		fmt.Fprintf(&b, "Icon=%s\n", escapeValue(e.Icon))
	}
	b.WriteString("Terminal=false\nX-GNOME-Autostart-enabled=true\n")
	return b.Bytes(), nil
}

// Executable возвращает путь, который нужно запускать при входе в систему.
// appImage — значение переменной APPIMAGE: у AppImage os.Executable указывает
// на точку монтирования, которая меняется при каждом запуске, поэтому путь
// к самому файлу AppImage важнее. Иначе — os.Executable с разрешёнными
// символическими ссылками.
func Executable(appImage string) (string, error) {
	if appImage != "" {
		return appImage, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("autostart: путь к исполняемому файлу: %w", err)
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	return exe, nil
}

// ExecLine собирает значение ключа Exec: аргументы с зарезервированными
// символами — в двойных кавычках с экранированием ", `, $ и \, знак % удвоен,
// а затем всё значение экранируется как строка (Desktop Entry Specification).
func ExecLine(exe string, args ...string) string {
	parts := make([]string, 0, 1+len(args))
	for _, a := range append([]string{exe}, args...) {
		parts = append(parts, quoteArg(a))
	}
	return escapeValue(strings.Join(parts, " "))
}

// reserved — символы, из-за которых аргумент Exec берётся в кавычки.
const reserved = " \t\n\"'\\><~|&;$*?#()`"

func quoteArg(a string) string {
	a = strings.ReplaceAll(a, "%", "%%")
	if a != "" && !strings.ContainsAny(a, reserved) {
		return a
	}
	r := strings.NewReplacer(`"`, `\"`, "`", "\\`", `$`, `\$`, `\`, `\\`)
	return `"` + r.Replace(a) + `"`
}

// escapeValue экранирует значение ключа: \ → \\, перевод строки, табуляция
// и возврат каретки — \n, \t, \r.
func escapeValue(s string) string {
	r := strings.NewReplacer(`\`, `\\`, "\n", `\n`, "\t", `\t`, "\r", `\r`)
	return r.Replace(s)
}

// disabled сообщает, что в группе [Desktop Entry] запись отключена.
func disabled(data []byte) bool {
	sc := bufio.NewScanner(bytes.NewReader(data))
	inEntry := false
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			inEntry = line == "[Desktop Entry]"
			continue
		}
		if !inEntry {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		if (key == "Hidden" && value == "true") || (key == "X-GNOME-Autostart-enabled" && value == "false") {
			return true
		}
	}
	return false
}
