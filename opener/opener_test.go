package opener

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yarkovaleksei/go-desktop-kit/procrun"
)

// fake подменяет запуск: запоминает команду и возвращает заданный итог.
type fake struct {
	res     procrun.Result
	running bool
	err     error
	got     []procrun.Command
}

func (f *fake) spawn(_ context.Context, c procrun.Command, _ time.Duration) (procrun.Result, bool, error) {
	f.got = append(f.got, c)
	return f.res, f.running, f.err
}

// newOpener — opener для ОС goos с подставным запуском; в PATH есть только found.
func newOpener(goos string, f *fake, env []string, found ...string) opener {
	return opener{
		goos:    goos,
		environ: func() []string { return env },
		lookPath: func(name string) (string, error) {
			if slices.Contains(found, name) {
				return "/bin/" + name, nil
			}
			return "", exec.ErrNotFound
		},
		spawn: f.spawn,
	}
}

func TestCommands(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "файл с пробелом.txt")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(dir, "нет", "такого")
	const site = "https://example.com/a?b=c&d=e"
	type call func(o opener) error
	open := func(p string) call { return func(o opener) error { return o.open(context.Background(), p) } }
	reveal := func(p string) call { return func(o opener) error { return o.reveal(context.Background(), p) } }
	address := func(a string) call { return func(o opener) error { return o.url(context.Background(), a) } }
	terminal := func(d string) call { return func(o opener) error { return o.terminal(context.Background(), d) } }
	tests := []struct {
		name  string
		goos  string
		found []string
		call  call
		path  string
		args  []string
		dir   string
	}{
		{name: "linux open", goos: "linux", call: open(file), path: "xdg-open", args: []string{file}},
		{name: "linux reveal файла открывает папку", goos: "linux", call: reveal(file), path: "xdg-open", args: []string{dir}},
		{name: "linux reveal несуществующего — ближайшая папка", goos: "linux", call: reveal(missing), path: "xdg-open", args: []string{dir}},
		{name: "linux url", goos: "linux", call: address(site), path: "xdg-open", args: []string{site}},
		{name: "linux terminal по умолчанию", goos: "linux", found: []string{"xterm", "x-terminal-emulator"}, call: terminal(dir), path: "/bin/x-terminal-emulator", dir: dir},
		{name: "linux terminal — первый найденный", goos: "linux", found: []string{"konsole", "xterm"}, call: terminal(missing), path: "/bin/konsole", dir: dir},
		{name: "freebsd как linux", goos: "freebsd", call: open(file), path: "xdg-open", args: []string{file}},
		{name: "darwin open", goos: "darwin", call: open(file), path: "open", args: []string{file}},
		{name: "darwin reveal", goos: "darwin", call: reveal(file), path: "open", args: []string{"-R", file}},
		{name: "darwin url", goos: "darwin", call: address(site), path: "open", args: []string{site}},
		{name: "darwin terminal", goos: "darwin", call: terminal(dir), path: "open", args: []string{"-a", "Terminal", dir}},
		{name: "windows open", goos: "windows", call: open(file), path: "explorer.exe", args: []string{file}},
		{name: "windows reveal", goos: "windows", call: reveal(file), path: "explorer.exe", args: []string{"/select,", file}},
		{name: "windows url", goos: "windows", call: address(site), path: "explorer.exe", args: []string{site}},
		{name: "windows terminal — Windows Terminal", goos: "windows", found: []string{"wt.exe"}, call: terminal(dir), path: "/bin/wt.exe", args: []string{"-d", dir}},
		{name: "windows terminal — cmd в новом окне", goos: "windows", call: terminal(dir), path: "cmd.exe", args: []string{"/c", "start", "cmd.exe"}, dir: dir},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fake{res: procrun.Result{Code: 0}}
			if err := tt.call(newOpener(tt.goos, f, nil, tt.found...)); err != nil {
				t.Fatal(err)
			}
			if len(f.got) != 1 {
				t.Fatalf("запусков: %d", len(f.got))
			}
			c := f.got[0]
			if c.Path != tt.path || !slices.Equal(c.Args, tt.args) || c.Dir != tt.dir {
				t.Fatalf("команда %q %q в %q, ожидалась %q %q в %q", c.Path, c.Args, c.Dir, tt.path, tt.args, tt.dir)
			}
		})
	}
}

func TestErrors(t *testing.T) {
	dir := t.TempDir()
	tests := []struct {
		name  string
		goos  string
		fake  fake
		call  func(o opener) error
		want  func(error) bool
		spawn bool
	}{
		{
			name: "схема file отклоняется",
			call: func(o opener) error { return o.url(context.Background(), "file:///etc/passwd") },
			want: func(err error) bool { return errors.Is(err, ErrScheme) },
		},
		{
			name: "схема javascript отклоняется",
			call: func(o opener) error { return o.url(context.Background(), "javascript:alert(1)") },
			want: func(err error) bool { return errors.Is(err, ErrScheme) },
		},
		{
			name: "адрес без хоста отклоняется",
			call: func(o opener) error { return o.url(context.Background(), "https:///путь") },
			want: func(err error) bool { return errors.Is(err, ErrScheme) },
		},
		{
			name: "схема приложения отклоняется",
			call: func(o opener) error { return o.url(context.Background(), "vscode://file/x") },
			want: func(err error) bool { return errors.Is(err, ErrScheme) },
		},
		{
			name: "open несуществующего файла",
			call: func(o opener) error { return o.open(context.Background(), filepath.Join(dir, "нет")) },
			want: func(err error) bool { return errors.Is(err, os.ErrNotExist) },
		},
		{
			name: "нет терминала",
			call: func(o opener) error { return o.terminal(context.Background(), dir) },
			want: func(err error) bool { return errors.Is(err, ErrNoTerminal) },
		},
		{
			name: "быстрый выход с ненулевым кодом — ошибка с первой строкой stderr",
			fake: fake{res: procrun.Result{Code: 4, Stderr: []byte("\nxdg-open: нет обработчика\nещё")}},
			call: func(o opener) error { return o.open(context.Background(), dir) },
			want: func(err error) bool {
				return err != nil && strings.HasSuffix(err.Error(), "кодом 4: xdg-open: нет обработчика")
			},
			spawn: true,
		},
		{
			name:  "программа ещё работает — успех",
			fake:  fake{res: procrun.Result{Code: -1}, running: true},
			call:  func(o opener) error { return o.open(context.Background(), dir) },
			want:  func(err error) bool { return err == nil },
			spawn: true,
		},
		{
			name:  "ошибка запуска передаётся",
			fake:  fake{res: procrun.Result{Code: -1}, err: exec.ErrNotFound},
			call:  func(o opener) error { return o.open(context.Background(), dir) },
			want:  func(err error) bool { return errors.Is(err, exec.ErrNotFound) },
			spawn: true,
		},
		{
			name:  "код explorer.exe не проверяется",
			goos:  "windows",
			fake:  fake{res: procrun.Result{Code: 1}},
			call:  func(o opener) error { return o.reveal(context.Background(), dir) },
			want:  func(err error) bool { return err == nil },
			spawn: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			goos := tt.goos
			if goos == "" {
				goos = "linux"
			}
			f := tt.fake
			err := tt.call(newOpener(goos, &f, nil))
			if !tt.want(err) {
				t.Fatalf("неожиданный итог: %v", err)
			}
			if (len(f.got) > 0) != tt.spawn {
				t.Fatalf("запусков: %d", len(f.got))
			}
		})
	}
}

// TestCleanEnv: окружение запущенной программы без следов AppImage.
func TestCleanEnv(t *testing.T) {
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
			if got := cleanEnv(tt.env); !slices.Equal(got, tt.want) {
				t.Fatalf("\n получено %q\nожидалось %q", got, tt.want)
			}
		})
	}
}

// TestEnvPassedToProgram: запуск получает очищенное окружение.
func TestEnvPassedToProgram(t *testing.T) {
	f := &fake{}
	env := []string{"APPDIR=/tmp/.mount_A", "APPIMAGE=/a/App.AppImage", "PATH=/tmp/.mount_A/usr/bin:/usr/bin"}
	if err := newOpener("linux", f, env).url(context.Background(), "http://localhost:8080/"); err != nil {
		t.Fatal(err)
	}
	got := f.got[0].Env
	if !slices.Equal(got, []string{"PATH=/usr/bin"}) {
		t.Fatalf("%q", got)
	}
}

func TestNearestDir(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "f")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	home, _ := os.UserHomeDir()
	tests := []struct {
		name, path, want string
	}{
		{"каталог", dir, dir},
		{"файл — его каталог", file, dir},
		{"несуществующий путь — ближайший выше", filepath.Join(dir, "a", "b", "c"), dir},
		{"пустой путь — домашний каталог", "", home},
		{"путь с лишними элементами", dir + string(filepath.Separator) + "." + string(filepath.Separator), dir},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := NearestDir(tt.path); got != tt.want {
				t.Fatalf("%q, ожидалось %q", got, tt.want)
			}
		})
	}
}
