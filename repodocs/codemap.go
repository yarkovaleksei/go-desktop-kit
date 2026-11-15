package repodocs

import (
	"errors"
	"fmt"
	"go/doc"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// RenderCodeMap собирает текст карты кода. Если карта нарушает инварианты
// (см. [CheckCodeMap]), текст всё равно возвращается, а ошибка перечисляет
// проблемы.
func RenderCodeMap(c Config) (string, error) {
	text, problems := buildCodeMap(c.withDefaults())
	return text, problemsError(problems)
}

// CheckCodeMap проверяет карту кода: каждый Go-пакет и каждая страница
// перечислены ровно в одной области, перечисленные пакеты, страницы, пути и
// документы существуют, у пакетов есть комментарий `// Package`, у страниц —
// описание, а файл карты совпадает со сгенерированным. Устаревший или
// отсутствующий файл карты сверяется, только когда остальных проблем нет.
func CheckCodeMap(c Config) []Problem {
	c = c.withDefaults()
	text, problems := buildCodeMap(c)
	if len(problems) > 0 {
		return problems
	}
	got, err := os.ReadFile(c.abs(c.CodeMap))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return []Problem{{File: c.CodeMap, Text: fmt.Sprintf("карты кода нет: выполните `%s`", c.MapCommand)}}
	case err != nil:
		return []Problem{{File: c.CodeMap, Text: err.Error()}}
	case string(got) != text:
		return []Problem{{File: c.CodeMap, Text: fmt.Sprintf("карта кода устарела: выполните `%s` и закоммитьте результат", c.MapCommand)}}
	}
	return nil
}

// problemsError собирает проблемы в одну ошибку, по строке на проблему.
func problemsError(problems []Problem) error {
	if len(problems) == 0 {
		return nil
	}
	lines := make([]string, len(problems))
	for i, p := range problems {
		lines[i] = p.String()
	}
	return errors.New(strings.Join(lines, "\n"))
}

// buildCodeMap собирает карту и все нарушения её инвариантов.
func buildCodeMap(c Config) (string, []Problem) {
	var problems []Problem
	add := func(file, format string, args ...any) {
		problems = append(problems, Problem{File: file, Text: fmt.Sprintf(format, args...)})
	}

	pkgs, err := goPackages(c)
	if err != nil {
		add(".", "обход пакетов: %v", err)
	}
	var pages []string
	if c.PagesDir != "" {
		pages, err = pageDirs(c)
		if err != nil {
			add(c.PagesDir, "каталог страниц: %v", err)
		}
	}

	// Каждый пакет и каждая страница принадлежат ровно одной области.
	owner := map[string]string{}
	claim := func(kind, name, area string) {
		key := kind + " " + name
		if prev, ok := owner[key]; ok {
			add(c.AreasFile, "%s %s указан в двух областях: «%s» и «%s»", kind, name, prev, area)
			return
		}
		owner[key] = area
	}
	for _, a := range c.Areas {
		for _, p := range a.Packages {
			claim("пакет", slash(p), a.Title)
		}
		for _, p := range a.Pages {
			claim("страница", p, a.Title)
		}
	}
	for _, p := range pkgs {
		if _, ok := owner["пакет "+p]; !ok {
			add(c.AreasFile, "пакет %s не отнесён ни к одной области", p)
		}
		delete(owner, "пакет "+p)
	}
	for _, p := range pages {
		if _, ok := owner["страница "+p]; !ok {
			add(c.AreasFile, "страница %s не отнесена ни к одной области", p)
		}
		delete(owner, "страница "+p)
	}
	stale := make([]string, 0, len(owner))
	for k := range owner {
		stale = append(stale, k)
	}
	sort.Strings(stale)
	for _, k := range stale {
		add(c.AreasFile, "указан несуществующий %s (область «%s»)", k, owner[k])
	}

	var b strings.Builder
	source := "комментариев `// Package`"
	if c.PagesDir != "" {
		source = "комментариев `// Package` и описаний страниц"
	}
	fmt.Fprintf(&b, "# Карта кода\n\n<!-- Сгенерировано `%s` из %s и %s. Не править вручную. -->\n\n", c.MapCommand, c.AreasFile, source)
	b.WriteString("Карта показывает, где лежит код каждой области и какие документы ей принадлежат. ")
	b.WriteString("После изменения поведения области обновите её документы в том же коммите. ")
	if c.PagesDir != "" {
		b.WriteString("Назначение пакета — первое предложение его комментария `// Package`, страницы — комментария её компонента: ")
	} else {
		b.WriteString("Назначение пакета — первое предложение его комментария `// Package`: ")
	}
	fmt.Fprintf(&b, "чтобы поправить описание, правьте комментарий и перегенерируйте карту (`%s`).\n", c.MapCommand)

	link := func(target string) string { return relLink(c.CodeMap, target) }
	for _, a := range c.Areas {
		fmt.Fprintf(&b, "\n## %s\n\n", a.Title)
		if len(a.Docs) == 0 {
			b.WriteString("Отдельного документа нет: правила области описаны комментариями пакетов.\n")
		} else {
			links := make([]string, 0, len(a.Docs))
			for _, d := range a.Docs {
				file, _, _ := strings.Cut(d, "#")
				if _, err := os.Stat(c.abs(file)); err != nil {
					add(c.AreasFile, "область «%s»: документа %s нет", a.Title, file)
				}
				links = append(links, fmt.Sprintf("[%s](%s)", d, link(d)))
			}
			fmt.Fprintf(&b, "Документы: %s.\n", strings.Join(links, ", "))
		}
		if len(a.Packages) > 0 {
			b.WriteString("\n| Пакет | Назначение |\n| --- | --- |\n")
			for _, p := range a.Packages {
				p = slash(p)
				s, err := packageSynopsis(c, p)
				switch {
				case errors.Is(err, fs.ErrNotExist):
					// Несуществующий пакет уже назван выше.
				case err != nil:
					add(p, "%v", err)
				case s == "":
					add(p, "у пакета нет комментария // Package")
				}
				target := p
				if p == "." {
					if _, err := os.Stat(c.abs("main.go")); err == nil {
						target = "main.go"
					}
				}
				fmt.Fprintf(&b, "| [`%s`](%s) | %s |\n", p, link(target), cell(s))
			}
		}
		if len(a.Pages) > 0 {
			b.WriteString("\n| Страница | Назначение |\n| --- | --- |\n")
			for _, p := range a.Pages {
				file := pageFile(c, p)
				s, err := pageSynopsis(c.abs(file), p)
				switch {
				case c.PagesDir == "" || !slices.Contains(pages, p):
					// Несуществующая страница уже названа выше.
				case errors.Is(err, fs.ErrNotExist):
					add(file, "у страницы %s нет компонента %s.tsx", p, p)
				case err != nil:
					add(file, "%v", err)
				case s == "":
					add(file, "у страницы %s нет описания: комментарий /** */ перед export function %s", p, p)
				}
				fmt.Fprintf(&b, "| [`%s`](%s) | %s |\n", p, link(file), cell(s))
			}
		}
		if len(a.Paths) > 0 {
			links := make([]string, 0, len(a.Paths))
			for _, p := range a.Paths {
				p = slash(p)
				if _, err := os.Stat(c.abs(p)); err != nil {
					add(c.AreasFile, "область «%s»: пути %s нет", a.Title, p)
				}
				links = append(links, fmt.Sprintf("[`%s`](%s)", p, link(p)))
			}
			fmt.Fprintf(&b, "\nЕщё: %s.\n", strings.Join(links, ", "))
		}
	}
	return b.String(), problems
}

// goPackages возвращает каталоги Go-пакетов репозитория от корня («.» —
// корень): каталоги, где есть .go-файл не из тестов.
func goPackages(c Config) ([]string, error) {
	seen := map[string]bool{}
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
			if rel == "." {
				return nil
			}
			name := d.Name()
			if c.skipped(rel, name) || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") {
				return filepath.SkipDir // каталоги с точкой и подчёркиванием Go игнорирует
			}
			if _, err := os.Stat(filepath.Join(p, "go.mod")); err == nil {
				return filepath.SkipDir // вложенный модуль — отдельный репозиторий кода
			}
			return nil
		}
		if strings.HasSuffix(d.Name(), ".go") && !strings.HasSuffix(d.Name(), "_test.go") {
			seen[path.Dir(rel)] = true
		}
		return nil
	})
	dirs := make([]string, 0, len(seen))
	for dir := range seen {
		dirs = append(dirs, dir)
	}
	sort.Strings(dirs)
	return dirs, err
}

// pageDirs возвращает имена папок в каталоге страниц.
func pageDirs(c Config) ([]string, error) {
	entries, err := os.ReadDir(c.abs(c.PagesDir))
	if err != nil {
		return nil, err
	}
	var pages []string
	for _, e := range entries {
		if e.IsDir() {
			pages = append(pages, e.Name())
		}
	}
	return pages, nil
}

func pageFile(c Config, page string) string {
	return path.Join(c.PagesDir, page, page+".tsx")
}

// docPrefix — вступление комментария пакета, которое в карту не попадает:
// «Package имя» и «Command имя», с тире или без.
var docPrefix = regexp.MustCompile(`^(Package|Command) \S+\s+(—\s+)?`)

// packageSynopsis возвращает первое предложение комментария пакета без
// вступления, с заглавной буквы. Пустая строка — комментария нет.
func packageSynopsis(c Config, dir string) (string, error) {
	files, err := filepath.Glob(filepath.Join(c.abs(dir), "*.go"))
	if err != nil {
		return "", err
	}
	if len(files) == 0 {
		return "", fs.ErrNotExist
	}
	sort.Strings(files)
	fset := token.NewFileSet()
	var text strings.Builder
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, f, nil, parser.PackageClauseOnly|parser.ParseComments)
		if err != nil {
			return "", err
		}
		if file.Doc != nil {
			text.WriteString(file.Doc.Text())
			text.WriteString("\n")
		}
	}
	var p doc.Package
	s := docPrefix.ReplaceAllString(p.Synopsis(text.String()), "")
	if r, size := utf8.DecodeRuneInString(s); size > 0 {
		s = string(unicode.ToUpper(r)) + s[size:]
	}
	return s, nil
}

var (
	jsDoc       = regexp.MustCompile(`(?s)/\*\*(.*?)\*/`)
	sentenceEnd = regexp.MustCompile(`^(.*?[.!?…])(\s|$)`)
	// headerLine — строка, допустимая до комментария модуля: импорт, его
	// продолжение, пустая строка или однострочный комментарий.
	headerLine = regexp.MustCompile(`^(import\b|\s*$|//|\s+\S|\})`)
)

// pageSynopsis возвращает назначение страницы: первое предложение
// комментария /** */ прямо перед объявлением её компонента, а если его нет —
// первого комментария /** */, перед которым только импорты (комментарий
// модуля). Пустая строка — описания нет.
func pageSynopsis(file, page string) (string, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return "", err
	}
	src := string(data)
	decl := regexp.MustCompile(`\nexport\s+(default\s+)?(function\s+|const\s+)` + regexp.QuoteMeta(page) + `\b`)
	if loc := decl.FindStringIndex(src); loc != nil {
		head := strings.TrimRight(src[:loc[0]], " \t\r\n")
		if strings.HasSuffix(head, "*/") {
			if j := strings.LastIndex(head, "/**"); j >= 0 {
				return firstSentence(jsDocText(head[j+3 : len(head)-2])), nil
			}
		}
	}
	if loc := jsDoc.FindStringSubmatchIndex(src); loc != nil {
		for _, l := range strings.Split(src[:loc[0]], "\n") {
			if !headerLine.MatchString(l) {
				return "", nil
			}
		}
		return firstSentence(jsDocText(src[loc[2]:loc[3]])), nil
	}
	return "", nil
}

// jsDocText превращает тело комментария /** … */ в одну строку без звёздочек.
func jsDocText(body string) string {
	var parts []string
	for _, l := range strings.Split(body, "\n") {
		l = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(l), "*"))
		if l != "" {
			parts = append(parts, l)
		}
	}
	return strings.Join(parts, " ")
}

// firstSentence оставляет первое предложение описания.
func firstSentence(s string) string {
	if m := sentenceEnd.FindStringSubmatch(s); m != nil {
		return m[1]
	}
	return s
}

// relLink — относительная ссылка из файла карты на путь от корня
// репозитория, с якорем или без.
func relLink(codeMap, target string) string {
	file, anchor, hasAnchor := strings.Cut(target, "#")
	rel, err := filepath.Rel(filepath.FromSlash(path.Dir(codeMap)), filepath.FromSlash(file))
	if err != nil {
		rel = file
	}
	rel = filepath.ToSlash(rel)
	if hasAnchor {
		rel += "#" + anchor
	}
	return rel
}

// cell готовит текст к ячейке таблицы Markdown.
func cell(s string) string {
	return strings.ReplaceAll(strings.Join(strings.Fields(s), " "), "|", `\|`)
}
