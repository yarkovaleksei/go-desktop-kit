// Package appimageenv убирает из окружения следы AppImage для программ, которые запускает приложение.
//
// AppRun и Wails задают переменные для самого приложения и дописывают
// каталоги точки монтирования $APPDIR в списки путей. Программе, запущенной
// из приложения, они мешают: GTK и WebKit искали бы модули внутри AppImage,
// а новый AppImage после замены — в исчезнувшем каталоге старого.
package appimageenv

import (
	"path/filepath"
	"slices"
	"strings"
)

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

// Clean возвращает окружение без следов AppImage. Вне AppImage (APPDIR не
// задан) окружение не меняется.
func Clean(env []string) []string {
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
