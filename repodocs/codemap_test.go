package repodocs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeTree создаёт файлы во временном каталоге и возвращает его.
func writeTree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, body := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// demoFiles — небольшой репозиторий без нарушений.
func demoFiles() map[string]string {
	return map[string]string{
		"go.mod":                 "module example.com/demo\n\ngo 1.26\n",
		"main.go":                "// Package main — demo запускает приложение. Подробности ниже.\npackage main\n",
		"internal/app/app.go":    "// Package app связывает Wails | сервисы.\n//\n// Второй абзац.\npackage app\n",
		"internal/app/x_test.go": "// Package app — тестовый комментарий не берётся.\npackage app\n",
		"docs/dev.md":            "# Разработка\n",
		"scripts/build.sh":       "#!/bin/sh\n",
		"frontend/src/pages/HomePage/HomePage.tsx": "import { Box } from '@mui/material';\n\n" +
			"/**\n * Главная: название и ссылка\n * на документацию. Второе предложение.\n */\nexport function HomePage() {\n  return null;\n}\n",
	}
}

func demoAreas() []Area {
	return []Area{
		{Title: "Вход", Docs: []string{"docs/dev.md#разработка"}, Packages: []string{".", "internal/app"}},
		{Title: "Интерфейс", Pages: []string{"HomePage"}, Paths: []string{"scripts/build.sh"}},
	}
}

func demoConfig(root string) Config {
	return Config{Root: root, Areas: demoAreas(), PagesDir: "frontend/src/pages", MapCommand: "task docs:map"}
}

// TestRenderCodeMap закрепляет формат карты целиком.
func TestRenderCodeMap(t *testing.T) {
	root := writeTree(t, demoFiles())
	got, err := RenderCodeMap(demoConfig(root))
	if err != nil {
		t.Fatalf("карта не собирается:\n%v", err)
	}
	want := "# Карта кода\n\n" +
		"<!-- Сгенерировано `task docs:map` из internal/repodocs/areas.go и комментариев `// Package` и описаний страниц. Не править вручную. -->\n\n" +
		"Карта показывает, где лежит код каждой области и какие документы ей принадлежат. " +
		"После изменения поведения области обновите её документы в том же коммите. " +
		"Назначение пакета — первое предложение его комментария `// Package`, страницы — комментария её компонента: " +
		"чтобы поправить описание, правьте комментарий и перегенерируйте карту (`task docs:map`).\n" +
		"\n## Вход\n\n" +
		"Документы: [docs/dev.md#разработка](dev.md#разработка).\n" +
		"\n| Пакет | Назначение |\n| --- | --- |\n" +
		"| [`.`](../main.go) | Demo запускает приложение. |\n" +
		"| [`internal/app`](../internal/app) | Связывает Wails \\| сервисы. |\n" +
		"\n## Интерфейс\n\n" +
		"Отдельного документа нет: правила области описаны комментариями пакетов.\n" +
		"\n| Страница | Назначение |\n| --- | --- |\n" +
		"| [`HomePage`](../frontend/src/pages/HomePage/HomePage.tsx) | Главная: название и ссылка на документацию. |\n" +
		"\nЕщё: [`scripts/build.sh`](../scripts/build.sh).\n"
	if got != want {
		t.Errorf("карта:\n%s\nожидалась:\n%s", got, want)
	}
}

// TestRenderCodeMapWithoutPages: без каталога страниц шапка о страницах молчит.
func TestRenderCodeMapWithoutPages(t *testing.T) {
	files := demoFiles()
	delete(files, "frontend/src/pages/HomePage/HomePage.tsx")
	root := writeTree(t, files)
	areas := demoAreas()[:1]
	got, err := RenderCodeMap(Config{Root: root, Areas: areas, CodeMap: "code-map.md"})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{
		"Сгенерировано `" + DefaultMapCommand + "` из internal/repodocs/areas.go и комментариев `// Package`. ",
		"первое предложение его комментария `// Package`: чтобы",
		"[`.`](main.go)", // карта в корне — ссылки без ../
		"[docs/dev.md#разработка](docs/dev.md#разработка)",
	} {
		if !strings.Contains(got, s) {
			t.Errorf("в карте нет %q:\n%s", s, got)
		}
	}
	if strings.Contains(got, "страниц") {
		t.Errorf("карта без страниц упоминает страницы:\n%s", got)
	}
}

// TestCodeMapProblems: каждая ошибка таблицы областей даёт свою проблему.
func TestCodeMapProblems(t *testing.T) {
	tests := []struct {
		name string
		edit func(files map[string]string, areas []Area) []Area
		want []string
	}{
		{
			name: "пакет вне областей",
			edit: func(f map[string]string, a []Area) []Area {
				f["updater/updater.go"] = "// Package updater обновляет.\npackage updater\n"
				return a
			},
			want: []string{"internal/repodocs/areas.go: пакет updater не отнесён ни к одной области"},
		},
		{
			name: "пакет в двух областях",
			edit: func(_ map[string]string, a []Area) []Area {
				a[1].Packages = []string{"internal/app"}
				return a
			},
			want: []string{"internal/repodocs/areas.go: пакет internal/app указан в двух областях: «Вход» и «Интерфейс»"},
		},
		{
			name: "пакет без комментария",
			edit: func(f map[string]string, a []Area) []Area {
				f["internal/app/app.go"] = "package app\n"
				return a
			},
			want: []string{"internal/app: у пакета нет комментария // Package"},
		},
		{
			name: "несуществующий пакет",
			edit: func(_ map[string]string, a []Area) []Area {
				a[0].Packages = append(a[0].Packages, "internal/gone")
				return a
			},
			want: []string{"internal/repodocs/areas.go: указан несуществующий пакет internal/gone (область «Вход»)"},
		},
		{
			name: "страница вне областей",
			edit: func(f map[string]string, a []Area) []Area {
				f["frontend/src/pages/SettingsPage/SettingsPage.tsx"] = "/** Настройки. */\nexport function SettingsPage() {}\n"
				return a
			},
			want: []string{"internal/repodocs/areas.go: страница SettingsPage не отнесена ни к одной области"},
		},
		{
			name: "страница без описания",
			edit: func(f map[string]string, a []Area) []Area {
				f["frontend/src/pages/HomePage/HomePage.tsx"] = "export function HomePage() {}\n"
				return a
			},
			want: []string{"frontend/src/pages/HomePage/HomePage.tsx: у страницы HomePage нет описания: комментарий /** */ перед export function HomePage"},
		},
		{
			name: "страница без компонента",
			edit: func(f map[string]string, a []Area) []Area {
				delete(f, "frontend/src/pages/HomePage/HomePage.tsx")
				f["frontend/src/pages/HomePage/index.ts"] = "export {};\n"
				return a
			},
			want: []string{"frontend/src/pages/HomePage/HomePage.tsx: у страницы HomePage нет компонента HomePage.tsx"},
		},
		{
			name: "несуществующая страница",
			edit: func(_ map[string]string, a []Area) []Area {
				a[1].Pages = append(a[1].Pages, "GonePage")
				return a
			},
			want: []string{"internal/repodocs/areas.go: указан несуществующий страница GonePage (область «Интерфейс»)"},
		},
		{
			name: "несуществующий путь",
			edit: func(_ map[string]string, a []Area) []Area {
				a[1].Paths = append(a[1].Paths, "www")
				return a
			},
			want: []string{"internal/repodocs/areas.go: область «Интерфейс»: пути www нет"},
		},
		{
			name: "несуществующий документ",
			edit: func(_ map[string]string, a []Area) []Area {
				a[0].Docs = append(a[0].Docs, "docs/gone.md#раздел")
				return a
			},
			want: []string{"internal/repodocs/areas.go: область «Вход»: документа docs/gone.md нет"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			files := demoFiles()
			areas := tt.edit(files, demoAreas())
			root := writeTree(t, files)
			c := demoConfig(root)
			c.Areas = areas
			got := strings.Join(problemStrings(CheckCodeMap(c)), "\n")
			if got != strings.Join(tt.want, "\n") {
				t.Errorf("проблемы:\n%s\nожидались:\n%s", got, strings.Join(tt.want, "\n"))
			}
			if _, err := RenderCodeMap(c); err == nil || err.Error() != got {
				t.Errorf("RenderCodeMap вернул ошибку %v, ожидалась с теми же проблемами", err)
			}
		})
	}
}

func problemStrings(ps []Problem) []string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = p.String()
	}
	return out
}

// TestCheckCodeMapFile: файл карты сверяется со сгенерированной картой.
func TestCheckCodeMapFile(t *testing.T) {
	root := writeTree(t, demoFiles())
	c := demoConfig(root)
	mapFile := filepath.Join(root, "docs", "code-map.md")

	if got := problemStrings(CheckCodeMap(c)); len(got) != 1 || got[0] != "docs/code-map.md: карты кода нет: выполните `task docs:map`" {
		t.Errorf("без файла карты: %q", got)
	}

	text, err := RenderCodeMap(c)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mapFile, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := CheckCodeMap(c); len(got) != 0 {
		t.Errorf("актуальная карта: %v", got)
	}

	// Комментарий пакета изменился, карта — нет.
	app := filepath.Join(root, "internal", "app", "app.go")
	if err := os.WriteFile(app, []byte("// Package app делает другое.\npackage app\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	want := "docs/code-map.md: карта кода устарела: выполните `task docs:map` и закоммитьте результат"
	if got := problemStrings(CheckCodeMap(c)); len(got) != 1 || got[0] != want {
		t.Errorf("устаревшая карта: %q", got)
	}

	// При других проблемах об устаревшей карте не говорится: её всё равно перегенерируют.
	if err := os.WriteFile(app, []byte("package app\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := problemStrings(CheckCodeMap(c)); len(got) != 1 || got[0] != "internal/app: у пакета нет комментария // Package" {
		t.Errorf("карта с проблемой пакета: %q", got)
	}
}

// TestGoPackages: какие каталоги считаются пакетами.
func TestGoPackages(t *testing.T) {
	root := writeTree(t, map[string]string{
		"go.mod":                       "module example.com/demo\n",
		"main.go":                      "package main\n",
		"a/a.go":                       "package a\n",
		"a/b/b_linux.go":               "//go:build linux\n\npackage b\n",
		"onlytests/x_test.go":          "package onlytests\n",
		"a/testdata/t.go":              "package t\n",
		".hidden/h.go":                 "package h\n",
		"_old/o.go":                    "package o\n",
		"frontend/node_modules/m/m.go": "package m\n",
		"tools/go.mod":                 "module example.com/tools\n",
		"tools/t.go":                   "package tools\n",
		"build/gen.go":                 "package gen\n",
		"frontend/dist/d.go":           "package d\n",
		"dist/kept.go":                 "package kept\n",
	})
	got, err := goPackages(Config{Root: root, SkipDirs: []string{"build", "frontend/dist/"}})
	if err != nil {
		t.Fatal(err)
	}
	want := ". a a/b dist"
	if strings.Join(got, " ") != want {
		t.Errorf("пакеты %q, ожидались %q", strings.Join(got, " "), want)
	}
}

// TestPackageSynopsis: вступление комментария убирается, первая буква — заглавная.
func TestPackageSynopsis(t *testing.T) {
	tests := []struct{ doc, want string }{
		{"// Package updater обновляет приложение. Ещё.\n", "Обновляет приложение."},
		{"// Package main — demo запускает окно.\n", "Demo запускает окно."},
		{"// Command relkit собирает выпуск.\n", "Собирает выпуск."},
		{"// Relkit собирает выпуск.\n", "Relkit собирает выпуск."},
		{"/*\nPackage multi описан\nблочным комментарием.\n*/\n", "Описан блочным комментарием."},
		{"// Не комментарий пакета.\n\n", ""},
		{"", ""},
	}
	for _, tt := range tests {
		root := writeTree(t, map[string]string{"p/p.go": tt.doc + "package p\n"})
		got, err := packageSynopsis(Config{Root: root}, "p")
		if err != nil {
			t.Fatal(err)
		}
		if got != tt.want {
			t.Errorf("%q: %q, ожидалось %q", tt.doc, got, tt.want)
		}
	}
}

// TestPageSynopsis: где ищется описание страницы.
func TestPageSynopsis(t *testing.T) {
	tests := []struct{ name, src, want string }{
		{"перед export function", "import a from 'a';\n\n/** Главная страница. Ещё. */\nexport function HomePage() {}\n", "Главная страница."},
		{"перед export function после кода", "import a from 'a';\n\nconst x = 1;\n\n/** Главная после кода. */\nexport function HomePage() {}\n", "Главная после кода."},
		{"перед export default function", "/**\n * Главная\n * страница.\n */\nexport default function HomePage() {}\n", "Главная страница."},
		{"перед export const", "/** Главная — коротко */\nexport const HomePage = () => null;\n", "Главная — коротко"},
		{"комментарий модуля после импортов", "import {\n  a,\n} from 'a';\n// служебное\n\n/** Модуль главной. */\nconst x = 1;\nexport function HomePage() {}\n", "Модуль главной."},
		{"комментарий после кода не считается", "const x = 1;\n/** Чужой комментарий. */\nexport function Other() {}\nexport function HomePage() {}\n", ""},
		{"комментарий другой функции не берётся", "import a from 'a';\nconst y = 2;\n/** Помощник. */\nfunction helper() {}\n\nexport function HomePage() {}\n", ""},
		{"нет комментария", "export function HomePage() {}\n", ""},
		{"имя-префикс не путается", "const z = 0;\n/** Не та. */\nexport function HomePageOld() {}\nexport function HomePage() {}\n", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := writeTree(t, map[string]string{"HomePage.tsx": tt.src})
			got, err := pageSynopsis(filepath.Join(root, "HomePage.tsx"), "HomePage")
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("%q, ожидалось %q", got, tt.want)
			}
		})
	}
}
