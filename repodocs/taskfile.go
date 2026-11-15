package repodocs

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"regexp"
	"strings"
)

// taskfileNames — имена корневого Taskfile, которые ищутся по порядку.
var taskfileNames = []string{"Taskfile.yml", "Taskfile.yaml", "taskfile.yml", "taskfile.yaml"}

var (
	yamlKey    = regexp.MustCompile(`^(\s*)['"]?([A-Za-z0-9_][\w:.-]*?)['"]?:(?:\s+(.*?))?\s*$`)
	yamlList   = regexp.MustCompile(`^\[(.*)\]$`)
	maxInclude = 10 // глубина includes: защита от циклов
)

// loadTasks читает имена задач, которые можно вызвать из корня: задачи
// корневого Taskfile и включённых файлов с префиксом пространства имён
// (без него при flatten: true) и их aliases. Задачи с internal: true не
// считаются. Нет Taskfile — пустой набор без проблем.
//
// Разбирается только то подмножество YAML, которое пишут в Taskfile:
// ключи по отступам, строки без многострочных значений.
func loadTasks(c Config) (map[string]bool, []Problem) {
	names := map[string]bool{}
	for _, n := range taskfileNames {
		if _, err := os.Stat(c.abs(n)); err == nil {
			var problems []Problem
			readTaskfile(c, n, "", names, &problems, 0)
			return names, problems
		}
	}
	return names, nil
}

// taskfileEntry — раздел tasks или includes одного Taskfile.
type taskfileEntry struct {
	name     string
	value    string // includes: путь в короткой записи
	taskfile string
	flatten  bool
	internal bool
	optional bool
	aliases  []string
}

func readTaskfile(c Config, rel, prefix string, names map[string]bool, problems *[]Problem, depth int) {
	data, err := os.ReadFile(c.abs(rel))
	if err != nil {
		*problems = append(*problems, Problem{File: rel, Text: err.Error()})
		return
	}
	tasks, includes := parseTaskfile(string(data))
	for _, t := range tasks {
		if t.internal {
			continue
		}
		names[prefix+t.name] = true
		for _, a := range t.aliases {
			names[prefix+a] = true
		}
	}
	for _, inc := range includes {
		file := inc.taskfile
		if file == "" {
			file = inc.value
		}
		if file == "" || strings.Contains(file, "{{") || inc.internal {
			continue // путь из переменной не вычислить; внутренние задачи не вызываются
		}
		target := path.Clean(path.Join(path.Dir(rel), file))
		if st, err := os.Stat(c.abs(target)); err == nil && st.IsDir() {
			target = path.Join(target, "Taskfile.yml")
		}
		if _, err := os.Stat(c.abs(target)); errors.Is(err, fs.ErrNotExist) {
			if !inc.optional {
				*problems = append(*problems, Problem{File: rel, Text: fmt.Sprintf("включённого Taskfile %s нет", target)})
			}
			continue
		}
		if depth >= maxInclude {
			*problems = append(*problems, Problem{File: rel, Text: "includes вложены глубже десяти уровней"})
			continue
		}
		next := prefix + inc.name + ":"
		if inc.flatten {
			next = prefix
		}
		readTaskfile(c, target, next, names, problems, depth+1)
	}
}

// parseTaskfile разбирает разделы tasks и includes.
func parseTaskfile(text string) (tasks, includes []taskfileEntry) {
	var (
		section     string
		childIndent = -1
		propIndent  = -1
		cur         *taskfileEntry
	)
	flush := func() {
		if cur == nil {
			return
		}
		switch section {
		case "tasks":
			tasks = append(tasks, *cur)
		case "includes":
			includes = append(includes, *cur)
		}
		cur = nil
	}
	for _, line := range strings.Split(text, "\n") {
		trim := strings.TrimSpace(line)
		if trim == "" || strings.HasPrefix(trim, "#") {
			continue
		}
		m := yamlKey.FindStringSubmatch(line)
		indent := len(line) - len(strings.TrimLeft(line, " "))
		if indent == 0 {
			flush()
			section, childIndent = "", -1
			if m != nil {
				section = m[2]
			}
			continue
		}
		if section != "tasks" && section != "includes" || m == nil {
			continue
		}
		if childIndent < 0 {
			childIndent = indent
		}
		key, value := m[2], unquote(stripComment(m[3]))
		switch {
		case indent == childIndent:
			flush()
			cur, propIndent = &taskfileEntry{name: key, value: value}, -1
		case cur != nil && indent > childIndent:
			if propIndent < 0 {
				propIndent = indent
			}
			if indent != propIndent {
				continue // ключи глубже свойств задачи: vars, env и подобные
			}
			switch key {
			case "taskfile":
				cur.taskfile = value
			case "flatten":
				cur.flatten = value == "true"
			case "internal":
				cur.internal = value == "true"
			case "optional":
				cur.optional = value == "true"
			case "aliases":
				if l := yamlList.FindStringSubmatch(value); l != nil {
					for _, a := range strings.Split(l[1], ",") {
						if a = unquote(strings.TrimSpace(a)); a != "" {
							cur.aliases = append(cur.aliases, a)
						}
					}
				}
			}
		}
	}
	flush()
	return tasks, includes
}

// stripComment убирает комментарий в конце значения YAML.
func stripComment(s string) string {
	if i := strings.Index(s, " #"); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(s)
}

func unquote(s string) string {
	if len(s) >= 2 && (s[0] == '\'' || s[0] == '"') && s[len(s)-1] == s[0] {
		return s[1 : len(s)-1]
	}
	return s
}
