// Package repodocs строит карту кода репозитория и проверяет, что документы не разошлись с кодом.
//
// # Карта кода
//
// Карта (обычно docs/code-map.md) собирается из таблицы областей [Area]
// и первых предложений комментариев `// Package` и JSDoc страниц
// интерфейса. По ней агент находит нужный участок кода, а после изменения —
// документы, которые обязан обновить в том же коммите. [CheckCodeMap]
// требует, чтобы каждый Go-пакет и каждая страница принадлежали ровно одной
// области, перечисленные пути и документы существовали, у пакетов и страниц
// были описания, а закоммиченная карта совпадала со сгенерированной.
//
// Проект держит таблицу областей в internal/repodocs/areas.go и вызывает
// пакет из теста:
//
//	var update = flag.Bool("update", false, "перезаписать docs/code-map.md")
//
//	func TestCodeMap(t *testing.T) {
//		c := repodocs.Config{Root: "../..", Areas: Areas, MapCommand: "wails3 task docs:map"}
//		if *update {
//			text, err := repodocs.RenderCodeMap(c)
//			if err != nil {
//				t.Fatal(err)
//			}
//			if err := os.WriteFile("../../docs/code-map.md", []byte(text), 0o644); err != nil {
//				t.Fatal(err)
//			}
//			return
//		}
//		for _, p := range repodocs.CheckCodeMap(c) {
//			t.Error(p)
//		}
//	}
//
// # Проверка документов
//
// [CheckDocs] находит в Markdown-документах утверждения, которые можно
// сверить механически: относительные ссылки и якоря, пути репозитория в
// `обратных кавычках`, задачи Taskfile (`wails3 task <имя>`) и скрипты
// `yarn <скрипт>`. Смысл текста проверка не понимает.
//
// Пакет работает только со стандартной библиотекой и файловой системой: Git,
// сеть и CGO ему не нужны.
package repodocs

import (
	"fmt"
	"path"
	"path/filepath"
	"strings"
)

// Area — область кода с документами-владельцами.
type Area struct {
	// Title — название области, заголовок раздела карты.
	Title string
	// Docs — документы-владельцы: правила и процессы области, пути от
	// корня репозитория, можно с якорем (docs/development.md#сборка). Пусто,
	// если устройство области описано только комментариями пакетов.
	Docs []string
	// Packages — каталоги Go-пакетов от корня репозитория; «.» — пакет в
	// корне. Порядок — порядок строк в карте.
	Packages []string
	// Pages — имена страниц: папок в Config.PagesDir.
	Pages []string
	// Paths — прочие каталоги и файлы области: фронтенд, скрипты, ресурсы.
	Paths []string
}

// Config описывает репозиторий для карты кода и проверки документов.
// Все пути — от Root, с разделителем `/`.
type Config struct {
	// Root — корень репозитория.
	Root string
	// Areas — области в порядке карты.
	Areas []Area
	// AreasFile — файл с таблицей областей; упоминается в проблемах.
	// По умолчанию internal/repodocs/areas.go.
	AreasFile string
	// CodeMap — файл карты кода. По умолчанию docs/code-map.md.
	CodeMap string
	// MapCommand — команда, которая перегенерирует карту; попадает в шапку
	// карты и в подсказку об устаревшей карте. По умолчанию
	// `go test ./internal/repodocs -run TestCodeMap -update`.
	MapCommand string
	// PagesDir — каталог страниц интерфейса (frontend/src/pages): папка на
	// страницу, компонент в <PagesDir>/<Страница>/<Страница>.tsx. Пусто —
	// страниц нет.
	PagesDir string
	// SkipDirs — каталоги, которые не обходятся: в них не ищутся пакеты и
	// документы, а пути внутри них в документах не проверяются (результаты
	// сборки вроде frontend/dist). Элемент без `/` — имя каталога на любой
	// глубине (bin), с `/` — путь от корня (frontend/dist). Каталоги .git,
	// node_modules и testdata пропускаются всегда; при поиске пакетов — ещё
	// начинающиеся с точки или подчёркивания и вложенные модули Go.
	SkipDirs []string
	// Docs — какие Markdown-файлы проверяет CheckDocs: файлы, каталоги (все
	// .md внутри) и шаблоны path.Match (docs/*.md), пути от корня. Пусто —
	// все .md репозитория вне SkipDirs.
	Docs []string
	// TaskRunners — команды, после которых в документах стоит имя задачи
	// Taskfile. По умолчанию только `wails3 task`.
	TaskRunners []string
	// PackageJSON — package.json со скриптами для `yarn <скрипт>`.
	// По умолчанию frontend/package.json.
	PackageJSON string
}

// Умолчания Config.
const (
	DefaultAreasFile   = "internal/repodocs/areas.go"
	DefaultCodeMap     = "docs/code-map.md"
	DefaultMapCommand  = "go test ./internal/repodocs -run TestCodeMap -update"
	DefaultPackageJSON = "frontend/package.json"
)

// DefaultTaskRunners — умолчание Config.TaskRunners.
var DefaultTaskRunners = []string{"wails3 task"}

func (c Config) withDefaults() Config {
	if c.AreasFile == "" {
		c.AreasFile = DefaultAreasFile
	}
	if c.CodeMap == "" {
		c.CodeMap = DefaultCodeMap
	}
	if c.MapCommand == "" {
		c.MapCommand = DefaultMapCommand
	}
	if len(c.TaskRunners) == 0 {
		c.TaskRunners = DefaultTaskRunners
	}
	if c.PackageJSON == "" {
		c.PackageJSON = DefaultPackageJSON
	}
	if c.Root == "" {
		c.Root = "."
	}
	return c
}

// abs переводит путь от корня репозитория в путь файловой системы.
func (c Config) abs(rel string) string {
	return filepath.Join(c.Root, filepath.FromSlash(rel))
}

// skipped сообщает, что каталог rel (имя name) не обходится.
func (c Config) skipped(rel, name string) bool {
	if name == ".git" || name == "node_modules" || name == "testdata" {
		return true
	}
	for _, s := range c.SkipDirs {
		s = strings.Trim(s, "/")
		if strings.Contains(s, "/") {
			if rel == s {
				return true
			}
		} else if name == s {
			return true
		}
	}
	return false
}

// skippedPath сообщает, что путь от корня лежит в пропускаемом каталоге.
// testdata здесь не пропускается: пути к данным тестов в документах
// проверяются.
func (c Config) skippedPath(rel string) bool {
	parts := strings.Split(rel, "/")
	for i := range parts {
		if parts[i] != "testdata" && c.skipped(strings.Join(parts[:i+1], "/"), parts[i]) {
			return true
		}
	}
	return false
}

// Problem — одно найденное расхождение: файл (путь от корня, разделитель
// `/`), строка (0 — файл целиком) и описание для разработчика.
type Problem struct {
	File string
	Line int
	Text string
}

func (p Problem) String() string {
	if p.Line > 0 {
		return fmt.Sprintf("%s:%d: %s", p.File, p.Line, p.Text)
	}
	return fmt.Sprintf("%s: %s", p.File, p.Text)
}

// slash приводит путь к виду от корня с разделителем `/`.
func slash(p string) string { return path.Clean(filepath.ToSlash(p)) }
