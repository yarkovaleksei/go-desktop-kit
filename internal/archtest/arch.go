// Package archtest проверяет правила репозитория: допустимые импорты пакетов
// и наличие комментария пакета. Сама проверка запускается тестом.
package archtest

import (
	"bufio"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// wailsxDir — единственный каталог, которому разрешено импортировать Wails.
const wailsxDir = "wailsx"

// wailsPrefix — начало пути импорта любого пакета Wails.
const wailsPrefix = "github.com/wailsapp/wails"

// Прочие пути, разрешённые всем пакетам кроме стандартной библиотеки и самого модуля.
var commonAllowed = []string{"golang.org/x/sys"}

// Пути, разрешённые только wailsx: Wails и D-Bus, который Wails и так приносит.
var wailsxAllowed = []string{wailsPrefix, "github.com/godbus/dbus/v5"}

// FindModuleRoot поднимается от dir до каталога с go.mod и возвращает его и путь модуля.
func FindModuleRoot(dir string) (root, module string, err error) {
	dir, err = filepath.Abs(dir)
	if err != nil {
		return "", "", err
	}
	for {
		module, err = readModulePath(filepath.Join(dir, "go.mod"))
		if err == nil {
			return dir, module, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", "", err
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", "", errors.New("go.mod не найден")
		}
		dir = parent
	}
}

func readModulePath(goMod string) (string, error) {
	f, err := os.Open(goMod)
	if err != nil {
		return "", err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if rest, ok := strings.CutPrefix(line, "module "); ok {
			return strings.Trim(strings.TrimSpace(rest), `"`), nil
		}
	}
	if err := sc.Err(); err != nil {
		return "", err
	}
	return "", fmt.Errorf("в %s нет директивы module", goMod)
}

// Check обходит пакеты модуля в root и возвращает нарушения правил,
// по одному на строку, в стабильном порядке. Файлы разбираются без учёта
// ограничений сборки, поэтому проверяются и файлы чужих ОС.
func Check(root, module string) ([]string, error) {
	type pkgInfo struct {
		name       string
		hasDoc     bool
		hasNonTest bool
	}
	pkgs := map[string]*pkgInfo{}
	var violations []string
	fset := token.NewFileSet()

	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			name := d.Name()
			if p != root && (strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") || name == "testdata" || name == "vendor") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		dir := path.Dir(rel)

		f, err := parser.ParseFile(fset, p, nil, parser.ImportsOnly|parser.ParseComments)
		if err != nil {
			return err
		}
		isTest := strings.HasSuffix(p, "_test.go")
		info := pkgs[dir]
		if info == nil {
			info = &pkgInfo{}
			pkgs[dir] = info
		}
		if !isTest {
			info.hasNonTest = true
			info.name = f.Name.Name
			if f.Doc != nil && docMatches(f.Name.Name, f.Doc.Text()) {
				info.hasDoc = true
			}
		}
		for _, imp := range f.Imports {
			ip, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				return err
			}
			if msg := importViolation(dir, module, ip); msg != "" {
				violations = append(violations, fmt.Sprintf("%s: %s", rel, msg))
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	for dir, info := range pkgs {
		if info.hasNonTest && !info.hasDoc {
			violations = append(violations, fmt.Sprintf("%s: нет комментария пакета «// Package %s …»", dir, info.name))
		}
	}
	sort.Strings(violations)
	return violations, nil
}

// docMatches требует у обычного пакета комментарий «Package имя …»;
// у команды (package main) достаточно любого комментария пакета.
func docMatches(name, doc string) bool {
	if name == "main" {
		return strings.TrimSpace(doc) != ""
	}
	return strings.HasPrefix(doc, "Package "+name+" ")
}

// importViolation возвращает описание нарушения или пустую строку.
func importViolation(dir, module, ip string) string {
	inWailsx := dir == wailsxDir || strings.HasPrefix(dir, wailsxDir+"/")
	if hasPathPrefix(ip, wailsPrefix) && !inWailsx {
		return fmt.Sprintf("импорт %s вне %s", ip, wailsxDir)
	}
	if ip == "C" || isStdlib(ip) || hasPathPrefix(ip, module) {
		return ""
	}
	for _, a := range commonAllowed {
		if hasPathPrefix(ip, a) {
			return ""
		}
	}
	if inWailsx {
		for _, a := range wailsxAllowed {
			if hasPathPrefix(ip, a) {
				return ""
			}
		}
	}
	return fmt.Sprintf("запрещённая зависимость %s", ip)
}

// isStdlib считает пакетом стандартной библиотеки путь без точки в первом элементе.
func isStdlib(ip string) bool {
	first, _, _ := strings.Cut(ip, "/")
	return !strings.Contains(first, ".")
}

// hasPathPrefix сравнивает пути импорта по целым элементам.
func hasPathPrefix(ip, prefix string) bool {
	return ip == prefix || strings.HasPrefix(ip, prefix+"/")
}
