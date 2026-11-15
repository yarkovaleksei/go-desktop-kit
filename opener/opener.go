// Package opener открывает файлы, папки и адреса программами системы по умолчанию и запускает терминал.
//
// Linux — xdg-open, macOS — open, Windows — explorer.exe. Программы
// запускаются через procrun.Spawn: они не привязаны к жизни приложения и
// переживают его выход (D-044). Ошибка возвращается, если программу не
// удалось запустить или она быстро завершилась с ненулевым кодом; у
// explorer.exe код не проверяется — он ненулевой и при успехе.
//
// Из окружения запущенной программы убираются следы AppImage: переменные,
// которые AppRun и Wails задают для самого приложения, и каталоги внутри
// $APPDIR в PATH, LD_LIBRARY_PATH и XDG_DATA_DIRS.
//
// Команды для всех ОС собираются в одном файле, а не в файлах _linux.go и
// т. п.: это данные без системных вызовов, и тесты проверяют их на любой ОС.
package opener

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/yarkovaleksei/go-desktop-kit/procrun"
)

// wait — сколько ждать завершения программы, чтобы заметить её быструю ошибку.
// Дольше программа считается открывшейся.
const wait = 2 * time.Second

// stderrLimit — сколько stderr программы попадает в ошибку.
const stderrLimit = 4 << 10

var (
	// ErrScheme — адрес не http и не https или без хоста.
	ErrScheme = errors.New("поддерживаются только адреса http и https")
	// ErrNoTerminal — в системе не найден эмулятор терминала.
	ErrNoTerminal = errors.New("не найден эмулятор терминала")
	// ErrNoDir — у пути нет ни одного существующего каталога выше.
	ErrNoDir = errors.New("не найден существующий каталог")
)

// linuxTerminals — терминалы Linux в порядке выбора: сначала терминал по
// умолчанию Debian и Ubuntu, затем распространённые.
var linuxTerminals = []string{
	"x-terminal-emulator", "gnome-terminal", "konsole", "xfce4-terminal", "kitty", "alacritty", "xterm",
}

// opener собирает и запускает команды; поля подменяются в тестах.
type opener struct {
	goos     string
	environ  func() []string
	lookPath func(string) (string, error)
	spawn    func(ctx context.Context, c procrun.Command, wait time.Duration) (procrun.Result, bool, error)
}

var system = opener{goos: runtime.GOOS, environ: os.Environ, lookPath: exec.LookPath, spawn: procrun.Spawn}

// Open открывает файл программой по умолчанию, а папку — в файловом менеджере.
func Open(ctx context.Context, path string) error { return system.open(ctx, path) }

// Reveal показывает файл или папку в файловом менеджере. На macOS и Windows
// объект выделяется, на Linux открывается содержащая его папка (выделение
// делает wailsx.Opener средствами Wails). Несуществующий путь открывает
// ближайший существующий каталог выше.
func Reveal(ctx context.Context, path string) error { return system.reveal(ctx, path) }

// URL открывает адрес в браузере по умолчанию. Схемы, кроме http и https,
// отклоняются (ErrScheme): file:, javascript: и обработчики приложений не
// открываются.
func URL(ctx context.Context, address string) error { return system.url(ctx, address) }

// Terminal запускает терминал системы в каталоге dir или в ближайшем
// существующем выше.
func Terminal(ctx context.Context, dir string) error { return system.terminal(ctx, dir) }

// NearestDir возвращает сам каталог или ближайший существующий выше по пути:
// каталога, о котором идёт речь, может уже не быть. Для пустого пути —
// домашний каталог. Пустая строка — существующего каталога нет.
func NearestDir(path string) string {
	if path == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		return home
	}
	dir := filepath.Clean(path)
	for {
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			return dir
		}
		up := filepath.Dir(dir)
		if up == dir {
			return ""
		}
		dir = up
	}
}

func (o opener) open(ctx context.Context, path string) error {
	if _, err := os.Stat(path); err != nil {
		return fmt.Errorf("открыть %s: %w", path, err)
	}
	switch o.goos {
	case "darwin":
		return o.run(ctx, procrun.Command{Path: "open", Args: []string{path}})
	case "windows":
		return o.runAnyCode(ctx, procrun.Command{Path: "explorer.exe", Args: []string{path}})
	default:
		return o.run(ctx, procrun.Command{Path: "xdg-open", Args: []string{path}})
	}
}

func (o opener) reveal(ctx context.Context, path string) error {
	if _, err := os.Stat(path); err != nil {
		dir := NearestDir(path)
		if dir == "" {
			return fmt.Errorf("показать %s: %w", path, ErrNoDir)
		}
		return o.open(ctx, dir)
	}
	switch o.goos {
	case "darwin":
		return o.run(ctx, procrun.Command{Path: "open", Args: []string{"-R", path}})
	case "windows":
		// «/select,» и путь — отдельные аргументы: так explorer понимает путь
		// с пробелами, который os/exec берёт в кавычки.
		return o.runAnyCode(ctx, procrun.Command{Path: "explorer.exe", Args: []string{"/select,", path}})
	default:
		return o.run(ctx, procrun.Command{Path: "xdg-open", Args: []string{filepath.Dir(filepath.Clean(path))}})
	}
}

func (o opener) url(ctx context.Context, address string) error {
	u, err := url.Parse(address)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("открыть адрес %q: %w", address, ErrScheme)
	}
	switch o.goos {
	case "darwin":
		return o.run(ctx, procrun.Command{Path: "open", Args: []string{address}})
	case "windows":
		return o.runAnyCode(ctx, procrun.Command{Path: "explorer.exe", Args: []string{address}})
	default:
		return o.run(ctx, procrun.Command{Path: "xdg-open", Args: []string{address}})
	}
}

func (o opener) terminal(ctx context.Context, dir string) error {
	d := NearestDir(dir)
	if d == "" {
		return fmt.Errorf("терминал в %s: %w", dir, ErrNoDir)
	}
	switch o.goos {
	case "darwin":
		return o.run(ctx, procrun.Command{Path: "open", Args: []string{"-a", "Terminal", d}})
	case "windows":
		if wt, err := o.lookPath("wt.exe"); err == nil {
			return o.run(ctx, procrun.Command{Path: wt, Args: []string{"-d", d}})
		}
		// start открывает cmd.exe в новом окне консоли; рабочий каталог он
		// наследует, поэтому путь не попадает в разбор аргументов cmd.
		return o.run(ctx, procrun.Command{Path: "cmd.exe", Args: []string{"/c", "start", "cmd.exe"}, Dir: d})
	default:
		for _, name := range linuxTerminals {
			if bin, err := o.lookPath(name); err == nil {
				return o.run(ctx, procrun.Command{Path: bin, Dir: d})
			}
		}
		return ErrNoTerminal
	}
}

// run запускает программу и считает ошибкой быстрый выход с ненулевым кодом.
func (o opener) run(ctx context.Context, c procrun.Command) error {
	return o.start(ctx, c, true)
}

// runAnyCode запускает программу, не проверяя код завершения.
func (o opener) runAnyCode(ctx context.Context, c procrun.Command) error {
	return o.start(ctx, c, false)
}

func (o opener) start(ctx context.Context, c procrun.Command, checkCode bool) error {
	c.Env = cleanEnv(o.environ())
	c.StderrLimit = stderrLimit
	res, running, err := o.spawn(ctx, c, wait)
	if err != nil || running || !checkCode || res.Code == 0 {
		return err
	}
	msg := fmt.Sprintf("%s завершилась с кодом %d", filepath.Base(c.Path), res.Code)
	if line := firstLine(string(res.Stderr)); line != "" {
		msg += ": " + line
	}
	return errors.New(msg)
}

// firstLine — первая непустая строка текста.
func firstLine(s string) string {
	for line := range strings.SplitSeq(s, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return line
		}
	}
	return ""
}

// appImageVars — переменные, которые AppRun и Wails задают для самого
// приложения; запущенным программам они мешают: GTK и WebKit искали бы
// модули внутри AppImage.
var appImageVars = []string{
	"APPDIR", "APPIMAGE", "ARGV0", "OWD",
	"GSETTINGS_SCHEMA_DIR", "WEBKIT_INJECTED_BUNDLE_PATH", "WEBKIT_DISABLE_DMABUF_RENDERER",
	"GTK_DATA_PREFIX", "GTK_EXE_PREFIX", "GTK_PATH", "GTK_IM_MODULE_FILE", "GTK_THEME",
	"GDK_PIXBUF_MODULE_FILE", "GI_TYPELIB_PATH", "GIO_MODULE_DIR",
}

// pathLists — переменные-списки путей, из которых убираются каталоги $APPDIR.
var pathLists = []string{"PATH", "LD_LIBRARY_PATH", "XDG_DATA_DIRS"}

// cleanEnv возвращает окружение без следов AppImage. Вне AppImage (APPDIR не
// задан) окружение не меняется.
func cleanEnv(env []string) []string {
	appdir := ""
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "APPDIR="); ok {
			appdir = filepath.Clean(v)
		}
	}
	if appdir == "" || appdir == "." {
		return env
	}
	out := make([]string, 0, len(env))
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		switch {
		case slices.Contains(appImageVars, k):
			continue
		case slices.Contains(pathLists, k):
			parts := slices.DeleteFunc(filepath.SplitList(v), func(p string) bool {
				p = filepath.Clean(p)
				return p == "." || p == appdir || strings.HasPrefix(p, appdir+string(filepath.Separator))
			})
			if len(parts) == 0 {
				continue
			}
			kv = k + "=" + strings.Join(parts, string(filepath.ListSeparator))
		}
		out = append(out, kv)
	}
	return out
}
