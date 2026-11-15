package repodocs

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

// CheckDocs находит в документах из Config.Docs расхождения с репозиторием:
//
//   - относительная ссылка ведёт на несуществующий файл, якорь — на
//     несуществующий заголовок или <a id>; внешние адреса и ссылки за
//     пределы репозитория не проверяются;
//   - путь в `обратных кавычках`, похожий на путь репозитория (первый его
//     каталог есть в корне или рядом с документом), не существует;
//   - задачи из `wails3 task <имя>` (и других Config.TaskRunners) нет в
//     Taskfile.yml с учётом includes; внутренние задачи не считаются;
//   - скрипта из `yarn <скрипт>` нет в Config.PackageJSON среди скриптов и
//     программ зависимостей.
//
// Шаблоны с <…>, *, {} и подобными знаками пропускаются. В блоках кода
// ссылки и пути не проверяются, а команды — только в блоках оболочки (sh,
// bash, console, powershell и без языка): пример конфигурации или кода
// другого проекта в блоке yaml или go проверку не роняет.
func CheckDocs(c Config) []Problem {
	c = c.withDefaults()
	var problems []Problem
	files, err := docFiles(c)
	if err != nil {
		problems = append(problems, Problem{File: ".", Text: fmt.Sprintf("обход документов: %v", err)})
	}
	tasks, taskProblems := loadTasks(c)
	problems = append(problems, taskProblems...)
	scripts, err := yarnScripts(c)
	if err != nil {
		problems = append(problems, Problem{File: c.PackageJSON, Text: err.Error()})
	}
	commands := commandPattern(c.TaskRunners)
	idx := anchorIndex{}

	for _, rel := range files {
		lines, err := readDoc(c.abs(rel))
		if err != nil {
			problems = append(problems, Problem{File: rel, Text: err.Error()})
			continue
		}
		dir := path.Dir(rel)
		for _, l := range lines {
			add := func(format string, args ...any) {
				problems = append(problems, Problem{File: rel, Line: l.n, Text: fmt.Sprintf(format, args...)})
			}
			if l.fence && !l.shell {
				continue
			}
			for _, m := range commands.FindAllStringSubmatch(l.text, -1) {
				if name := commandArg(m[2]); name != "" && !tasks[name] {
					add("задачи `%s %s` нет в Taskfile.yml", m[1], name)
				}
			}
			for _, m := range yarnCommand.FindAllStringSubmatch(l.text, -1) {
				if name := commandArg(m[1]); name != "" && !yarnBuiltins[name] && !scripts[name] {
					add("скрипта `yarn %s` нет в %s", name, c.PackageJSON)
				}
			}
			if l.fence {
				continue
			}
			plain := inlineCode.ReplaceAllString(l.text, "``")
			var targets []string
			for _, m := range mdLink.FindAllStringSubmatch(plain, -1) {
				targets = append(targets, m[1])
			}
			if m := refLink.FindStringSubmatch(plain); m != nil {
				targets = append(targets, m[1])
			}
			for _, t := range targets {
				checkLink(c, rel, dir, t, idx, add)
			}
			for _, m := range inlineCode.FindAllStringSubmatch(l.text, -1) {
				if p, ok := repoPath(c, dir, m[1]); ok {
					add("путь `%s` не существует", p)
				}
			}
		}
	}
	return problems
}

// docFiles возвращает проверяемые Markdown-файлы в порядке путей.
func docFiles(c Config) ([]string, error) {
	var files []string
	err := filepath.WalkDir(c.Root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(c.Root, p)
		if err != nil {
			return err
		}
		rel = slash(rel)
		if d.IsDir() {
			if rel != "." && c.skipped(rel, d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		// Символьные ссылки не обходятся: документ проверяется по месту, где лежит.
		if d.Type()&fs.ModeSymlink != 0 || !strings.HasSuffix(d.Name(), ".md") {
			return nil
		}
		if selectedDoc(c.Docs, rel) {
			files = append(files, rel)
		}
		return nil
	})
	sort.Strings(files)
	return files, err
}

// selectedDoc сообщает, входит ли документ в список Config.Docs.
func selectedDoc(docs []string, rel string) bool {
	if len(docs) == 0 {
		return true
	}
	for _, d := range docs {
		d = slash(d)
		if d == "." || rel == d || strings.HasPrefix(rel, d+"/") {
			return true
		}
		if ok, _ := path.Match(d, rel); ok {
			return true
		}
	}
	return false
}

// docLine — строка документа с номером. fence отмечает содержимое блоков
// кода, shell — что блок на языке оболочки.
type docLine struct {
	n     int
	text  string
	fence bool
	shell bool
}

// shellLangs — языки блоков кода, в которых проверяются команды.
var shellLangs = map[string]bool{
	"": true, "sh": true, "bash": true, "zsh": true, "shell": true, "console": true,
	"shell-session": true, "powershell": true, "pwsh": true, "ps1": true, "cmd": true, "bat": true,
}

var fenceOpen = regexp.MustCompile("^(`{3,}|~{3,})\\s*([^`\\s{]*)")

// readDoc читает документ построчно и отмечает строки внутри блоков кода.
func readDoc(file string) ([]docLine, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var lines []docLine
	fence, shell := "", false
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 16*1024*1024)
	for n := 1; sc.Scan(); n++ {
		t := sc.Text()
		trim := strings.TrimLeft(t, " \t>")
		if fence != "" {
			if strings.HasPrefix(trim, fence) && strings.TrimSpace(strings.TrimLeft(trim, fence[:1])) == "" {
				fence = ""
			} else {
				lines = append(lines, docLine{n: n, text: t, fence: true, shell: shell})
			}
			continue
		}
		if m := fenceOpen.FindStringSubmatch(trim); m != nil {
			fence, shell = m[1], shellLangs[strings.ToLower(m[2])]
			continue
		}
		lines = append(lines, docLine{n: n, text: t})
	}
	return lines, sc.Err()
}

var (
	inlineCode  = regexp.MustCompile("`([^`]+)`")
	mdLink      = regexp.MustCompile(`!?\[[^\]]*\]\(([^)\s]+)(?:\s+"[^"]*")?\)`)
	refLink     = regexp.MustCompile(`^\s{0,3}\[[^\]]+\]:\s+(\S+)`)
	htmlAnchor  = regexp.MustCompile(`<a\s+(?:id|name)="([^"]+)"`)
	headingLine = regexp.MustCompile(`^#{1,6}\s+(.*?)\s*#*\s*$`)
	headingLink = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	yarnCommand = regexp.MustCompile(`\byarn\s+(?:run\s+)?([A-Za-z@][\w:.@/-]*)`)
	lineSuffix  = regexp.MustCompile(`(:\d+(-\d+)?|#.*)$`)
)

// commandPattern — выражение для команд запуска задач: первая группа —
// команда, вторая — имя задачи. Совпадение ищется с самой левой позиции,
// поэтому `wails3 task x` находится один раз, а не ещё и как `task x`.
func commandPattern(runners []string) *regexp.Regexp {
	alt := make([]string, len(runners))
	for i, r := range runners {
		alt[i] = strings.ReplaceAll(regexp.QuoteMeta(strings.TrimSpace(r)), " ", `\s+`)
	}
	return regexp.MustCompile(`\b(` + strings.Join(alt, "|") + `)\s+([A-Za-z][\w:.-]*)`)
}

// commandArg убирает из имени задачи или скрипта знаки конца предложения.
func commandArg(s string) string { return strings.TrimRight(s, ".:") }

// yarnBuiltins — команды самого Yarn, а не скрипты package.json.
var yarnBuiltins = map[string]bool{
	"add": true, "bin": true, "cache": true, "config": true, "constraints": true, "dedupe": true,
	"dlx": true, "exec": true, "explain": true, "help": true, "info": true, "init": true,
	"install": true, "link": true, "node": true, "npm": true, "pack": true, "patch": true,
	"plugin": true, "rebuild": true, "remove": true, "run": true, "search": true, "set": true,
	"unlink": true, "unplug": true, "up": true, "upgrade-interactive": true, "version": true,
	"why": true, "workspace": true, "workspaces": true,
}

// yarnScripts читает имена скриптов и программ зависимостей, которые
// `yarn <имя>` тоже запускает: `vitest` из пакета vitest, `playwright` из
// @playwright/test. Имя программы берётся из имени пакета и его области.
// Нет файла — пустой набор без ошибки.
func yarnScripts(c Config) (map[string]bool, error) {
	names := map[string]bool{}
	data, err := os.ReadFile(c.abs(c.PackageJSON))
	if errors.Is(err, fs.ErrNotExist) {
		return names, nil
	}
	if err != nil {
		return names, err
	}
	var pkg struct {
		Scripts         map[string]string `json:"scripts"`
		Dependencies    map[string]string `json:"dependencies"`
		DevDependencies map[string]string `json:"devDependencies"`
	}
	if err := json.Unmarshal(data, &pkg); err != nil {
		return names, fmt.Errorf("разбор: %w", err)
	}
	for name := range pkg.Scripts {
		names[name] = true
	}
	for _, deps := range []map[string]string{pkg.Dependencies, pkg.DevDependencies} {
		for dep := range deps {
			scope, name, scoped := strings.Cut(strings.TrimPrefix(dep, "@"), "/")
			if scoped {
				names[scope] = true
				names[name] = true
			} else {
				names[dep] = true
			}
		}
	}
	return names, nil
}

// placeholder сообщает, что строка — шаблон (`pages/<Page>`, `*.md`,
// `{a,b}`, `internal/...`), а не путь или адрес.
func placeholder(s string) bool {
	return strings.ContainsAny(s, "<>*{}…|$[]?") || strings.Contains(s, "...")
}

// repoPath решает, похож ли текст в обратных кавычках на путь репозитория,
// и если похож, но не существует, возвращает его. Путь похож на путь
// репозитория, если в нём есть `/`, нет пробелов и первый его каталог есть
// в корне или рядом с документом. Путь ищется от корня и от каталога
// документа.
func repoPath(c Config, docDir, span string) (string, bool) {
	p := strings.TrimSpace(span)
	if !strings.Contains(p, "/") || strings.ContainsFunc(p, unicode.IsSpace) || placeholder(p) ||
		strings.Contains(p, "://") || strings.HasPrefix(p, "/") || strings.HasPrefix(p, "~") || strings.HasPrefix(p, "-") {
		return "", false
	}
	p = strings.TrimSuffix(lineSuffix.ReplaceAllString(p, ""), "/")
	p = strings.TrimPrefix(p, "./")
	if p == "" {
		return "", false
	}
	candidate := false
	for _, base := range []string{".", docDir} {
		rel := path.Clean(path.Join(base, p))
		if rel == ".." || strings.HasPrefix(rel, "../") || c.skippedPath(rel) {
			continue // за пределами репозитория или в результатах сборки
		}
		if _, err := os.Stat(c.abs(path.Join(base, firstDir(p)))); err != nil {
			continue // первого каталога пути здесь нет: это не путь репозитория
		}
		if _, err := os.Stat(c.abs(rel)); err == nil {
			return "", false
		}
		candidate = true
	}
	return p, candidate
}

// firstDir возвращает начало пути до первого каталога включительно, с
// ведущими `..`: для ../internal/x.go — ../internal.
func firstDir(p string) string {
	parts := strings.Split(p, "/")
	i := 0
	for i < len(parts)-1 && parts[i] == ".." {
		i++
	}
	return strings.Join(parts[:i+1], "/")
}

// checkLink проверяет одну ссылку документа rel.
func checkLink(c Config, rel, dir, target string, idx anchorIndex, add func(string, ...any)) {
	if strings.Contains(target, "://") || strings.HasPrefix(target, "mailto:") || placeholder(target) {
		return
	}
	file, anchor, _ := strings.Cut(target, "#")
	file, err := url.PathUnescape(file)
	if err != nil {
		add("ссылка %q не разбирается", target)
		return
	}
	targetRel := rel
	if file != "" {
		if strings.HasPrefix(file, "/") {
			add("ссылка %q абсолютная: нужна относительная", target)
			return
		}
		targetRel = path.Clean(path.Join(dir, file))
		if targetRel == ".." || strings.HasPrefix(targetRel, "../") {
			return // соседний репозиторий: в checkout CI его нет
		}
		if _, err := os.Stat(c.abs(targetRel)); err != nil {
			add("ссылка на несуществующий %s", targetRel)
			return
		}
	}
	if anchor == "" || !strings.HasSuffix(targetRel, ".md") {
		return
	}
	if a, err := url.PathUnescape(anchor); err == nil {
		anchor = a
	}
	if !idx.anchors(c.abs(targetRel))[strings.ToLower(anchor)] {
		add("в %s нет якоря #%s", targetRel, anchor)
	}
}

// slug повторяет правило якорей заголовков GitHub: нижний регистр, без
// знаков препинания, кроме дефиса и подчёркивания, пробелы — в дефисы.
// Кириллица сохраняется.
func slug(heading string) string {
	heading = headingLink.ReplaceAllString(heading, "$1")
	var b strings.Builder
	for _, r := range strings.ToLower(heading) {
		switch {
		case r == ' ':
			b.WriteRune('-')
		case r == '-' || r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.Is(unicode.Mn, r):
			b.WriteRune(r)
		}
	}
	return b.String()
}

// anchorIndex кэширует якоря Markdown-файлов: заголовки с суффиксами
// повторов и явные <a id>.
type anchorIndex map[string]map[string]bool

func (idx anchorIndex) anchors(file string) map[string]bool {
	if a, ok := idx[file]; ok {
		return a
	}
	a := map[string]bool{}
	idx[file] = a
	lines, err := readDoc(file)
	if err != nil {
		return a
	}
	seen := map[string]int{}
	for _, l := range lines {
		if l.fence {
			continue
		}
		for _, m := range htmlAnchor.FindAllStringSubmatch(l.text, -1) {
			a[strings.ToLower(m[1])] = true
		}
		h := headingLine.FindStringSubmatch(l.text)
		if h == nil {
			continue
		}
		s := slug(h[1])
		if k := seen[s]; k > 0 {
			a[fmt.Sprintf("%s-%d", s, k)] = true
		} else {
			a[s] = true
		}
		seen[s]++
	}
	return a
}
