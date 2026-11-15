// Package appdirs вычисляет каталоги настроек, данных, кэша и журнала приложения по правилам ОС.
//
// Resolve — чистая функция: окружение приходит через Env, каталоги не создаются,
// а пути строятся по правилам целевой ОС, а не той, где идут тесты.
//
// Умолчания:
//
//	Linux и прочие Unix: $XDG_CONFIG_HOME/<app> (иначе ~/.config/<app>),
//	                     $XDG_DATA_HOME/<app> (иначе ~/.local/share/<app>),
//	                     $XDG_CACHE_HOME/<app> (иначе ~/.cache/<app>)
//	macOS:               ~/Library/Application Support/<app> — настройки и данные,
//	                     ~/Library/Caches/<app>
//	Windows:             %AppData%\<app> — настройки, %LocalAppData%\<app> — данные,
//	                     %LocalAppData%\<app>\cache
//
// Журнал всегда лежит в Cache/logs. Относительные значения XDG_* игнорируются,
// как требует спецификация XDG.
//
// Переопределения через окружение с префиксом приложения (например, MYAPP):
// MYAPP_HOME переносит каталоги в подпапки одного корня (config, data, cache;
// журнал — cache/logs), а MYAPP_CONFIG_DIR, MYAPP_DATA_DIR и MYAPP_CACHE_DIR
// задают каталог по одному и важнее MYAPP_HOME. Относительный путь
// в переопределении и «~» отсчитываются от домашнего каталога, чтобы результат
// не зависел от того, откуда запущено приложение.
package appdirs

import (
	"errors"
	"fmt"
	"os"
	"path"
	"runtime"
	"strings"
)

// ErrNoHome возвращается, когда домашний каталог неизвестен и пути не из чего строить.
var ErrNoHome = errors.New("appdirs: домашний каталог пользователя не определён")

// Суффиксы переменных окружения после префикса приложения.
const (
	SuffixHome      = "_HOME"
	SuffixConfigDir = "_CONFIG_DIR"
	SuffixDataDir   = "_DATA_DIR"
	SuffixCacheDir  = "_CACHE_DIR"
)

// Env — всё, что Resolve берёт из среды выполнения. В тестах подставляется целиком.
type Env struct {
	GOOS   string                  // "linux", "darwin", "windows"
	Home   string                  // домашний каталог пользователя, абсолютный путь
	Getenv func(key string) string // чтение переменной окружения; nil — переменных нет
}

// FromEnvironment возвращает Env текущего процесса. Если домашний каталог
// не определяется, Home пуст и Resolve вернёт ErrNoHome.
func FromEnvironment() Env {
	home, _ := os.UserHomeDir()
	return Env{GOOS: runtime.GOOS, Home: home, Getenv: os.Getenv}
}

// Dirs — каталоги приложения. Все пути абсолютные и нормализованы по правилам целевой ОС.
type Dirs struct {
	Config string // настройки
	Data   string // данные пользователя
	Cache  string // то, что можно удалить без потерь
	Logs   string // журнал, всегда Cache/logs
}

// Resolve вычисляет каталоги приложения app. envPrefix — префикс переменных
// переопределения (например, "MYAPP"); пустой префикс отключает переопределения.
func Resolve(app, envPrefix string, env Env) (Dirs, error) {
	if app == "" {
		return Dirs{}, errors.New("appdirs: пустое имя приложения")
	}
	if env.Home == "" {
		return Dirs{}, ErrNoHome
	}
	if !isAbs(env.GOOS, env.Home) {
		return Dirs{}, fmt.Errorf("appdirs: домашний каталог %q не абсолютный", env.Home)
	}
	getenv := env.Getenv
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	override := func(suffix string) string {
		if envPrefix == "" {
			return ""
		}
		v := getenv(envPrefix + suffix)
		if v == "" {
			return ""
		}
		return absFromHome(env, v)
	}

	d := defaults(app, env, getenv)
	if root := override(SuffixHome); root != "" {
		d.Config = join(env.GOOS, root, "config")
		d.Data = join(env.GOOS, root, "data")
		d.Cache = join(env.GOOS, root, "cache")
	}
	if v := override(SuffixConfigDir); v != "" {
		d.Config = v
	}
	if v := override(SuffixDataDir); v != "" {
		d.Data = v
	}
	if v := override(SuffixCacheDir); v != "" {
		d.Cache = v
	}
	d.Logs = join(env.GOOS, d.Cache, "logs")
	return d, nil
}

func defaults(app string, env Env, getenv func(string) string) Dirs {
	goos, home := env.GOOS, env.Home
	switch goos {
	case "windows":
		roaming := winBase(getenv("AppData"), home, `AppData\Roaming`)
		local := winBase(getenv("LocalAppData"), home, `AppData\Local`)
		return Dirs{
			Config: join(goos, roaming, app),
			Data:   join(goos, local, app),
			// Кэш отдельной подпапкой: очистка кэша не должна задеть данные.
			Cache: join(goos, local, app, "cache"),
		}
	case "darwin":
		support := join(goos, home, "Library", "Application Support", app)
		return Dirs{
			Config: support,
			Data:   support,
			Cache:  join(goos, home, "Library", "Caches", app),
		}
	default:
		return Dirs{
			Config: join(goos, xdgBase(getenv("XDG_CONFIG_HOME"), home, ".config"), app),
			Data:   join(goos, xdgBase(getenv("XDG_DATA_HOME"), home, ".local/share"), app),
			Cache:  join(goos, xdgBase(getenv("XDG_CACHE_HOME"), home, ".cache"), app),
		}
	}
}

// xdgBase — значение XDG-переменной, если оно абсолютное, иначе home/fallback.
func xdgBase(v, home, fallback string) string {
	if v != "" && strings.HasPrefix(v, "/") {
		return v
	}
	return join("linux", home, fallback)
}

// winBase — значение %AppData% или %LocalAppData%, если оно абсолютное, иначе home\fallback.
func winBase(v, home, fallback string) string {
	if v != "" && isAbs("windows", v) {
		return v
	}
	return join("windows", home, fallback)
}

// absFromHome раскрывает «~» и отсчитывает относительный путь от домашнего каталога.
func absFromHome(env Env, p string) string {
	if strings.HasPrefix(p, "~") && (len(p) == 1 || p[1] == '/' || p[1] == '\\') {
		return join(env.GOOS, env.Home, p[1:])
	}
	if isAbs(env.GOOS, p) {
		return join(env.GOOS, p)
	}
	return join(env.GOOS, env.Home, p)
}

// Ниже — работа с путями целевой ОС, а не той, где идут тесты.

func join(goos string, parts ...string) string {
	if goos == "windows" {
		s := strings.ReplaceAll(strings.Join(parts, `\`), "/", `\`)
		return cleanWindows(s)
	}
	return path.Clean(strings.Join(parts, "/"))
}

func isAbs(goos, p string) bool {
	if goos == "windows" {
		p = strings.ReplaceAll(p, "/", `\`)
		return (len(p) >= 3 && p[1] == ':' && p[2] == '\\') || strings.HasPrefix(p, `\\`)
	}
	return strings.HasPrefix(p, "/")
}

// cleanWindows убирает повторные разделители, «.» и «..», не трогая префикс
// диска или сетевого пути.
func cleanWindows(p string) string {
	prefix := ""
	switch {
	case strings.HasPrefix(p, `\\`):
		prefix, p = `\\`, p[2:]
	case len(p) >= 2 && p[1] == ':':
		prefix, p = p[:2]+`\`, p[2:]
	}
	var out []string
	for _, part := range strings.Split(p, `\`) {
		switch part {
		case "", ".":
		case "..":
			if len(out) > 0 {
				out = out[:len(out)-1]
			}
		default:
			out = append(out, part)
		}
	}
	return prefix + strings.Join(out, `\`)
}
