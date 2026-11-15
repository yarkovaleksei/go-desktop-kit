package repodocs

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

const demoTaskfile = `version: '3'

includes:
  common: ./build/Taskfile.yml # общие задачи Wails
  linux:
    taskfile: ./build/linux
  flat:
    taskfile: ./build/flat.yml
    flatten: true
  gone:
    taskfile: ./missing.yml
    optional: true
  os: ./build/{{OS}}/Taskfile.yml
  hidden:
    taskfile: ./build/hidden.yml
    internal: true

tasks:
  check:
    summary: Проверки # комментарий
    aliases: [c, 'all']
    cmds:
      - task: lint:internal
  'docs:map':
    cmds: []
  lint:internal:
    internal: true
    vars:
      x: 1
`

// docsFiles — репозиторий для проверки документов.
func docsFiles() map[string]string {
	return map[string]string{
		"Taskfile.yml": demoTaskfile,
		"build/Taskfile.yml": "version: '3'\ntasks:\n  build:frontend:\n    vars:\n      internal: true\n    cmds: []\n" +
			"  go:mod:tidy:\n    internal: true\n",
		"build/linux/Taskfile.yml": "tasks:\n  package:\n    cmds: []\n",
		"build/flat.yml":           "tasks:\n    release:\n        cmds: []\n",
		"build/hidden.yml":         "tasks:\n  secret: {}\n",
		"frontend/package.json":    `{"scripts": {"typecheck": "tsc"}, "devDependencies": {"@playwright/test": "1", "vitest": "1"}}`,
		"internal/x/x.go":          "package x\n",
		"docs/a.md": "# Заголовок `кода` и «кавычки»\n\n## Повтор\n\n## Повтор\n\n<a id=\"Явный\"></a>\n\n" +
			"## [Ссылка](sub/c.md) в заголовке\n\n```sh\n# не заголовок\n```\n",
		"docs/sub/c.md": "# C\n",
		"docs/b.md": strings.Join([]string{
			"[ok](a.md#заголовок-кода-и-кавычки) [ok2](a.md#повтор-1) [ok3](../internal/x/x.go) [self](#раздел-b) [явный](a.md#явный) [заг](a.md#ссылка-в-заголовке) [кодир](a.md#%D0%BF%D0%BE%D0%B2%D1%82%D0%BE%D1%80)",
			"[битая](missing.md) [якорь](a.md#нет) [сосед](../../spec/AGENTS.md) [внешняя](https://example.com/x.md) [абс](/docs/a.md) [шаблон](pages/<Page>.md) [нет](a.md#не-заголовок)",
			"`internal/x/x.go` `internal/y/y.go` `internal/...` `internal/x/…` `pages/<Page>/` `docs/*.md` `x.go:12` `github.com/x/y` `frontend/dist/index.html` `../../spec/README.md` `internal/x/` `sub/c.md` `sub/gone.md` `../internal/x/x.go:3` `[link](missing3.md)` `internal/x/testdata/t.md` `internal/x/testdata/gone.json`",
			"`wails3 task check` `wails3 task c` `wails3 task all` `wails3 task docs:map`. `wails3 task common:build:frontend` `wails3 task linux:package` `wails3 task release` `wails3 task gone`",
			"`wails3 task lint:internal` `wails3 task common:go:mod:tidy` `wails3 task <имя>` `wails3 task hidden:secret` `wails3 task --list`",
			"`yarn typecheck` `yarn run typecheck` `yarn install` `yarn playwright` `yarn vitest` `yarn release` `yarn <скрипт>` `yarn run gone-run`",
			"## Раздел B",
			"```sh",
			"[в блоке](missing2.md) `internal/z/z.go` wails3 task gone:in-sh",
			"```",
			"```yaml",
			"  - wails3 task gone:in-yaml",
			"```",
			"````markdown",
			"```",
			"wails3 task gone:in-md",
			"````",
			"Задача wails3 task gone:prose.",
		}, "\n"),
		".github/pull_request_template.md": "[нет](missing.md)\n",
		"bin/notes.md":                     "[нет](missing.md)\n",
		"frontend/dist/x.md":               "[нет](missing.md)\n",
		"internal/x/testdata/t.md":         "[нет](missing.md)\n",
		"node_modules/p/README.md":         "[нет](missing.md)\n",
	}
}

func docsConfig(root string) Config {
	return Config{Root: root, SkipDirs: []string{"bin", "frontend/dist"}}
}

// TestCheckDocs: каждое правило срабатывает на своём нарушении и молчит на
// верной ссылке, шаблоне, внешнем адресе и чужом блоке кода.
func TestCheckDocs(t *testing.T) {
	root := writeTree(t, docsFiles())
	got := problemStrings(CheckDocs(docsConfig(root)))
	want := []string{
		".github/pull_request_template.md:1: ссылка на несуществующий .github/missing.md",
		"docs/b.md:2: ссылка на несуществующий docs/missing.md",
		"docs/b.md:2: в docs/a.md нет якоря #нет",
		`docs/b.md:2: ссылка "/docs/a.md" абсолютная: нужна относительная`,
		"docs/b.md:2: в docs/a.md нет якоря #не-заголовок",
		"docs/b.md:3: путь `internal/y/y.go` не существует",
		"docs/b.md:3: путь `sub/gone.md` не существует",
		"docs/b.md:3: путь `internal/x/testdata/gone.json` не существует",
		"docs/b.md:4: задачи `wails3 task gone` нет в Taskfile.yml",
		"docs/b.md:5: задачи `wails3 task lint:internal` нет в Taskfile.yml",
		"docs/b.md:5: задачи `wails3 task common:go:mod:tidy` нет в Taskfile.yml",
		"docs/b.md:5: задачи `wails3 task hidden:secret` нет в Taskfile.yml",
		"docs/b.md:6: скрипта `yarn release` нет в frontend/package.json",
		"docs/b.md:6: скрипта `yarn gone-run` нет в frontend/package.json",
		"docs/b.md:9: задачи `wails3 task gone:in-sh` нет в Taskfile.yml",
		"docs/b.md:18: задачи `wails3 task gone:prose` нет в Taskfile.yml",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("найдено:\n%s\nожидалось:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestCheckDocsSymlink: документ-ссылка не проверяется второй раз.
func TestCheckDocsSymlink(t *testing.T) {
	root := writeTree(t, map[string]string{"docs/a.md": "[нет](missing.md)\n"})
	if err := os.Symlink("a.md", filepath.Join(root, "docs", "link.md")); err != nil {
		t.Skipf("символьная ссылка не создаётся: %v", err)
	}
	got := problemStrings(CheckDocs(Config{Root: root}))
	if len(got) != 1 || got[0] != "docs/a.md:1: ссылка на несуществующий docs/missing.md" {
		t.Errorf("найдено %q", got)
	}
}

// TestCheckDocsSelection: Config.Docs ограничивает проверяемые документы.
func TestCheckDocsSelection(t *testing.T) {
	files := map[string]string{
		"README.md":      "[нет](missing.md)\n",
		"AGENTS.md":      "[нет](missing.md)\n",
		"docs/a.md":      "[нет](missing.md)\n",
		"docs/ui/b.md":   "[нет](missing.md)\n",
		"spec/plan/c.md": "[нет](missing.md)\n",
		"www/README.md":  "[нет](missing.md)\n",
	}
	root := writeTree(t, files)
	tests := []struct {
		docs []string
		want string
	}{
		{nil, "AGENTS.md README.md docs/a.md docs/ui/b.md spec/plan/c.md www/README.md"},
		{[]string{"README.md", "docs"}, "README.md docs/a.md docs/ui/b.md"},
		{[]string{"*.md", "docs/*.md"}, "AGENTS.md README.md docs/a.md"},
		{[]string{"./spec/"}, "spec/plan/c.md"},
		{[]string{"."}, "AGENTS.md README.md docs/a.md docs/ui/b.md spec/plan/c.md www/README.md"},
	}
	for _, tt := range tests {
		var got []string
		for _, p := range CheckDocs(Config{Root: root, Docs: tt.docs}) {
			got = append(got, p.File)
		}
		if strings.Join(got, " ") != tt.want {
			t.Errorf("Docs %q: %q, ожидалось %q", tt.docs, strings.Join(got, " "), tt.want)
		}
	}
}

// TestCheckDocsRunners: несколько команд запуска задач, без двойных находок.
func TestCheckDocsRunners(t *testing.T) {
	root := writeTree(t, map[string]string{
		"Taskfile.yml": "tasks:\n  check: {}\n",
		"README.md":    "`task check` `wails3 task check` `wails3 task gone` `task gone2` `go tool task x`\n",
	})
	got := problemStrings(CheckDocs(Config{Root: root, TaskRunners: []string{"task", "wails3 task", "go tool task"}}))
	want := []string{
		"README.md:1: задачи `wails3 task gone` нет в Taskfile.yml",
		"README.md:1: задачи `task gone2` нет в Taskfile.yml",
		"README.md:1: задачи `go tool task x` нет в Taskfile.yml",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("найдено:\n%s\nожидалось:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestCheckDocsBrokenSources: испорченные Taskfile и package.json — проблемы,
// а не падение; без них команды просто не находятся.
func TestCheckDocsBrokenSources(t *testing.T) {
	root := writeTree(t, map[string]string{
		"Taskfile.yml":          "includes:\n  lib: ./lib.yml\ntasks:\n  check: {}\n",
		"frontend/package.json": "{",
		"README.md":             "`wails3 task check` `yarn dev`\n",
	})
	got := problemStrings(CheckDocs(Config{Root: root}))
	want := []string{
		"Taskfile.yml: включённого Taskfile lib.yml нет",
		"frontend/package.json: разбор: unexpected end of JSON input",
		"README.md:1: скрипта `yarn dev` нет в frontend/package.json",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("найдено:\n%s\nожидалось:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	// Нет ни Taskfile, ни package.json: упоминания — проблемы, других нет.
	root = writeTree(t, map[string]string{"README.md": "`wails3 task check` `yarn dev`\n"})
	got = problemStrings(CheckDocs(Config{Root: root}))
	want = []string{
		"README.md:1: задачи `wails3 task check` нет в Taskfile.yml",
		"README.md:1: скрипта `yarn dev` нет в frontend/package.json",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("без источников:\n%s\nожидалось:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestLoadTasks: полный набор вызываемых задач.
func TestLoadTasks(t *testing.T) {
	root := writeTree(t, docsFiles())
	names, problems := loadTasks(docsConfig(root))
	if len(problems) != 0 {
		t.Errorf("проблемы: %v", problems)
	}
	var got []string
	for n := range names {
		got = append(got, n)
	}
	sort.Strings(got)
	want := "all c check common:build:frontend docs:map linux:package release"
	if strings.Join(got, " ") != want {
		t.Errorf("задачи %q, ожидались %q", strings.Join(got, " "), want)
	}
}

// TestIncludeCycle: Taskfile, включающий сам себя, не зацикливает проверку.
func TestIncludeCycle(t *testing.T) {
	root := writeTree(t, map[string]string{"Taskfile.yml": "includes:\n  self: ./Taskfile.yml\ntasks:\n  a: {}\n"})
	names, problems := loadTasks(Config{Root: root})
	if !names["a"] || !names["self:a"] || len(problems) != 1 || !strings.Contains(problems[0].Text, "глубже десяти") {
		t.Errorf("задачи %v, проблемы %v", names, problems)
	}
}

// TestSlug: якоря как у GitHub.
func TestSlug(t *testing.T) {
	tests := []struct{ heading, want string }{
		{"Быстрый старт", "быстрый-старт"},
		{"Контракт window.api", "контракт-windowapi"},
		{"`wails3 task check` и «кавычки»!", "wails3-task-check-и-кавычки"},
		{"snake_case и дефис-тут", "snake_case-и-дефис-тут"},
		{"[Ссылка](x.md) в заголовке", "ссылка-в-заголовке"},
		{"Процессы, задания и запись файлов", "процессы-задания-и-запись-файлов"},
	}
	for _, tt := range tests {
		if got := slug(tt.heading); got != tt.want {
			t.Errorf("slug(%q) = %q, ожидалось %q", tt.heading, got, tt.want)
		}
	}
}
