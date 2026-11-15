package appdirs

import (
	"errors"
	"os"
	"runtime"
	"testing"
)

func envOf(goos, home string, vars map[string]string) Env {
	return Env{GOOS: goos, Home: home, Getenv: func(k string) string { return vars[k] }}
}

func TestResolve(t *testing.T) {
	tests := []struct {
		name   string
		prefix string
		env    Env
		want   Dirs
	}{
		{
			name: "Linux по умолчанию",
			env:  envOf("linux", "/home/me", nil),
			want: Dirs{"/home/me/.config/app", "/home/me/.local/share/app", "/home/me/.cache/app", "/home/me/.cache/app/logs"},
		},
		{
			name: "Linux без Getenv",
			env:  Env{GOOS: "linux", Home: "/home/me"},
			want: Dirs{"/home/me/.config/app", "/home/me/.local/share/app", "/home/me/.cache/app", "/home/me/.cache/app/logs"},
		},
		{
			name: "Linux с XDG",
			env: envOf("linux", "/home/me", map[string]string{
				"XDG_CONFIG_HOME": "/x/conf", "XDG_DATA_HOME": "/x/data/", "XDG_CACHE_HOME": "/x/cache",
			}),
			want: Dirs{"/x/conf/app", "/x/data/app", "/x/cache/app", "/x/cache/app/logs"},
		},
		{
			name: "Linux: относительные XDG игнорируются",
			env: envOf("linux", "/home/me", map[string]string{
				"XDG_CONFIG_HOME": "conf", "XDG_DATA_HOME": "./data", "XDG_CACHE_HOME": "~/cache",
			}),
			want: Dirs{"/home/me/.config/app", "/home/me/.local/share/app", "/home/me/.cache/app", "/home/me/.cache/app/logs"},
		},
		{
			name: "FreeBSD как Linux",
			env:  envOf("freebsd", "/home/me", map[string]string{"XDG_CACHE_HOME": "/c"}),
			want: Dirs{"/home/me/.config/app", "/home/me/.local/share/app", "/c/app", "/c/app/logs"},
		},
		{
			name: "macOS по умолчанию",
			env:  envOf("darwin", "/Users/me", map[string]string{"XDG_CONFIG_HOME": "/x"}),
			want: Dirs{
				"/Users/me/Library/Application Support/app", "/Users/me/Library/Application Support/app",
				"/Users/me/Library/Caches/app", "/Users/me/Library/Caches/app/logs",
			},
		},
		{
			name: "Windows с AppData",
			env: envOf("windows", `C:\Users\me`, map[string]string{
				"AppData": `D:\Roam`, "LocalAppData": `D:\Local\`, "XDG_CONFIG_HOME": "/x",
			}),
			want: Dirs{`D:\Roam\app`, `D:\Local\app`, `D:\Local\app\cache`, `D:\Local\app\cache\logs`},
		},
		{
			name: "Windows без AppData и со слэшами",
			env:  envOf("windows", `C:/Users/me`, nil),
			want: Dirs{`C:\Users\me\AppData\Roaming\app`, `C:\Users\me\AppData\Local\app`, `C:\Users\me\AppData\Local\app\cache`, `C:\Users\me\AppData\Local\app\cache\logs`},
		},
		{
			name: "Windows: сетевой домашний каталог",
			env:  envOf("windows", `\\srv\home\me`, nil),
			want: Dirs{`\\srv\home\me\AppData\Roaming\app`, `\\srv\home\me\AppData\Local\app`, `\\srv\home\me\AppData\Local\app\cache`, `\\srv\home\me\AppData\Local\app\cache\logs`},
		},
		{
			name:   "_HOME переносит всё в один корень",
			prefix: "APP",
			env:    envOf("linux", "/home/me", map[string]string{"APP_HOME": "/portable", "XDG_CONFIG_HOME": "/x"}),
			want:   Dirs{"/portable/config", "/portable/data", "/portable/cache", "/portable/cache/logs"},
		},
		{
			name:   "_HOME на Windows",
			prefix: "APP",
			env:    envOf("windows", `C:\Users\me`, map[string]string{"APP_HOME": `E:/app-home`}),
			want:   Dirs{`E:\app-home\config`, `E:\app-home\data`, `E:\app-home\cache`, `E:\app-home\cache\logs`},
		},
		{
			name:   "точечные переменные важнее _HOME",
			prefix: "APP",
			env: envOf("linux", "/home/me", map[string]string{
				"APP_HOME": "/portable", "APP_CONFIG_DIR": "/etc/app", "APP_CACHE_DIR": "/tmp/app-cache",
			}),
			want: Dirs{"/etc/app", "/portable/data", "/tmp/app-cache", "/tmp/app-cache/logs"},
		},
		{
			name:   "точечные переменные без _HOME",
			prefix: "APP",
			env:    envOf("darwin", "/Users/me", map[string]string{"APP_DATA_DIR": "/Volumes/d"}),
			want: Dirs{
				"/Users/me/Library/Application Support/app", "/Volumes/d",
				"/Users/me/Library/Caches/app", "/Users/me/Library/Caches/app/logs",
			},
		},
		{
			name:   "относительный путь и ~ — от домашнего каталога",
			prefix: "APP",
			env:    envOf("linux", "/home/me", map[string]string{"APP_HOME": "portable/../p", "APP_DATA_DIR": "~/d"}),
			want:   Dirs{"/home/me/p/config", "/home/me/d", "/home/me/p/cache", "/home/me/p/cache/logs"},
		},
		{
			name:   "~ на Windows",
			prefix: "APP",
			env:    envOf("windows", `C:\Users\me`, map[string]string{"APP_CONFIG_DIR": `~\cfg`}),
			want:   Dirs{`C:\Users\me\cfg`, `C:\Users\me\AppData\Local\app`, `C:\Users\me\AppData\Local\app\cache`, `C:\Users\me\AppData\Local\app\cache\logs`},
		},
		{
			name: "пустой префикс отключает переопределения",
			env:  envOf("linux", "/home/me", map[string]string{"_HOME": "/x", "_CONFIG_DIR": "/y"}),
			want: Dirs{"/home/me/.config/app", "/home/me/.local/share/app", "/home/me/.cache/app", "/home/me/.cache/app/logs"},
		},
		{
			name:   "чужой префикс не действует",
			prefix: "APP",
			env:    envOf("linux", "/home/me", map[string]string{"OTHER_HOME": "/x"}),
			want:   Dirs{"/home/me/.config/app", "/home/me/.local/share/app", "/home/me/.cache/app", "/home/me/.cache/app/logs"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Resolve("app", tt.prefix, tt.env)
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("\nполучено  %+v\nожидалось %+v", got, tt.want)
			}
		})
	}
}

func TestResolveErrors(t *testing.T) {
	tests := []struct {
		name    string
		app     string
		env     Env
		wantNoH bool
	}{
		{"пустой Home", "app", envOf("linux", "", nil), true},
		{"пустой Home на Windows", "app", envOf("windows", "", map[string]string{"AppData": `C:\R`}), true},
		{"относительный Home", "app", envOf("linux", "home/me", nil), false},
		{"Home без диска на Windows", "app", envOf("windows", `Users\me`, nil), false},
		{"пустое имя приложения", "", envOf("linux", "/home/me", nil), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Resolve(tt.app, "APP", tt.env)
			if err == nil {
				t.Fatal("ожидалась ошибка")
			}
			if errors.Is(err, ErrNoHome) != tt.wantNoH {
				t.Errorf("errors.Is(err, ErrNoHome) = %v, want %v (%v)", !tt.wantNoH, tt.wantNoH, err)
			}
		})
	}
}

// Resolve не создаёт каталогов: домашний каталог остаётся пустым.
func TestResolveCreatesNothing(t *testing.T) {
	home := t.TempDir()
	env := Env{GOOS: runtime.GOOS, Home: home, Getenv: func(k string) string {
		if k == "APP_DATA_DIR" {
			return "data-here"
		}
		return ""
	}}
	d, err := Resolve("app", "APP", env)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(home)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("в %s появились записи %v (каталоги %+v)", home, entries, d)
	}
	for _, p := range []string{d.Config, d.Data, d.Cache, d.Logs} {
		if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s существует или недоступен: %v", p, err)
		}
	}
}

func TestFromEnvironment(t *testing.T) {
	env := FromEnvironment()
	if env.GOOS != runtime.GOOS || env.Getenv == nil {
		t.Errorf("FromEnvironment() = %+v", env)
	}
}
