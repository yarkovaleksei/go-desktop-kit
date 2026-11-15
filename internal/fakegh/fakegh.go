// Package fakegh подменяет GitHub CLI в тестах: тестовый бинарь, запущенный под именем gh, отвечает из файла состояния.
//
// Пакет тестов вызывает Run из TestMain:
//
//	func TestMain(m *testing.M) { os.Exit(fakegh.Run(m)) }
//
// Run копирует тестовый бинарь во временный каталог под именем gh, а
// Install кладёт этот каталог первым в PATH и задаёт файл состояния. Когда
// код под тестом запускает gh, стартует копия тестового бинаря: Run видит
// переменную окружения с путём состояния и вместо тестов отвечает как gh —
// по выпускам, вложениям и запускам из состояния — и записывает вызов в
// State.Calls. Так проверяется настоящий запуск gh без shell и сети на всех
// трёх ОС.
package fakegh

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

// Release, Asset и WorkflowRun — то, что отдаёт API GitHub, в тех же полях JSON.
type Release struct {
	ID         int64   `json:"id"`
	TagName    string  `json:"tag_name"`
	Name       string  `json:"name"`
	Draft      bool    `json:"draft"`
	Prerelease bool    `json:"prerelease"`
	Assets     []Asset `json:"assets"`
}

type Asset struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	State  string `json:"state"`
	Digest string `json:"digest"`
	URL    string `json:"browser_download_url"`
}

type WorkflowRun struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Event      string `json:"event"`
	HeadSHA    string `json:"head_sha"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	RunAttempt int    `json:"run_attempt"`
	URL        string `json:"html_url"`
}

// State — GitHub одного репозитория.
type State struct {
	Repo     string
	Releases []Release
	Contents map[int64]string // содержимое вложений по ID: отдаётся только то, что здесь есть
	Runs     []WorkflowRun
	// PublishKeepsURL — публикация не меняет адреса вложений: так ведёт себя
	// сломанный GitHub, проверка после публикации должна это заметить.
	PublishKeepsURL bool
	// PublishIgnored — публикация отвечает успехом, но ничего не меняет.
	PublishIgnored bool
	// Fail — любой вызов завершается ошибкой.
	Fail bool
	// Calls — аргументы каждого вызова gh по порядку.
	Calls [][]string
}

const envState = "FAKEGH_STATE"

var binDir string

// Run — тело TestMain. В процессе-подмене отвечает как gh, иначе готовит
// каталог с gh и запускает тесты.
func Run(m *testing.M) int {
	if path := os.Getenv(envState); path != "" {
		return serve(path, os.Args[1:], os.Stdout, os.Stderr)
	}
	dir, err := os.MkdirTemp("", "fakegh-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer os.RemoveAll(dir)
	if err := copyExecutable(filepath.Join(dir, exeName("gh"))); err != nil {
		fmt.Fprintln(os.Stderr, "fakegh:", err)
		return 1
	}
	binDir = dir
	return m.Run()
}

func exeName(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}

func copyExecutable(dst string) error {
	src, err := os.Executable()
	if err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// GH — подменённый gh одного теста.
type GH struct {
	t    testing.TB
	path string
}

// Install кладёт подменённый gh первым в PATH на время теста и записывает
// начальное состояние.
func Install(t testing.TB, st State) *GH {
	t.Helper()
	if binDir == "" {
		t.Fatal("fakegh: вызовите fakegh.Run из TestMain")
	}
	g := &GH{t: t, path: filepath.Join(t.TempDir(), "state.json")}
	g.Save(st)
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv(envState, g.path)
	// Бинарь с детектором гонок по умолчанию спит секунду перед выходом:
	// подмене gh, которая запускается на каждый вызов, это не нужно.
	t.Setenv("GORACE", strings.TrimSpace(os.Getenv("GORACE")+" atexit_sleep_ms=0"))
	return g
}

// Load читает текущее состояние, в том числе Calls.
func (g *GH) Load() State {
	g.t.Helper()
	st, err := load(g.path)
	if err != nil {
		g.t.Fatal(err)
	}
	return st
}

// Save заменяет состояние.
func (g *GH) Save(st State) {
	g.t.Helper()
	if err := save(g.path, st); err != nil {
		g.t.Fatal(err)
	}
}

// Called сообщает, был ли вызов, начинающийся с prefix (например,
// "release", "edit").
func (g *GH) Called(prefix ...string) bool {
	for _, c := range g.Load().Calls {
		if len(c) >= len(prefix) && strings.Join(c[:len(prefix)], "\x00") == strings.Join(prefix, "\x00") {
			return true
		}
	}
	return false
}

func load(path string) (State, error) {
	var st State
	data, err := os.ReadFile(path)
	if err != nil {
		return st, err
	}
	return st, json.Unmarshal(data, &st)
}

func save(path string, st State) error {
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

// serve отвечает на один вызов gh.
func serve(path string, args []string, stdout, stderr io.Writer) int {
	st, err := load(path)
	if err != nil {
		fmt.Fprintln(stderr, "fakegh:", err)
		return 1
	}
	st.Calls = append(st.Calls, args)
	code := answer(&st, args, stdout, stderr)
	if err := save(path, st); err != nil {
		fmt.Fprintln(stderr, "fakegh:", err)
		return 1
	}
	return code
}

func answer(st *State, args []string, stdout, stderr io.Writer) int {
	if st.Fail {
		fmt.Fprintln(stderr, "HTTP 502: Bad Gateway")
		return 1
	}
	writeJSON := func(v any) int {
		if err := json.NewEncoder(stdout).Encode(v); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		return 0
	}
	switch {
	case len(args) > 1 && args[0] == "api":
		var endpoint string
		slurp := false
		for i := 1; i < len(args); i++ {
			switch a := args[i]; {
			case a == "-H":
				i++
			case a == "--slurp":
				slurp = true
			case strings.HasPrefix(a, "-"):
			default:
				endpoint = a
			}
		}
		base := "repos/" + st.Repo + "/"
		rest, ok := strings.CutPrefix(endpoint, base)
		switch {
		case !ok:
		case rest == "releases?per_page=100" && slurp:
			return writeJSON([][]Release{st.Releases})
		case strings.HasPrefix(rest, "releases/assets/"):
			id, _ := strconv.ParseInt(strings.TrimPrefix(rest, "releases/assets/"), 10, 64)
			if body, ok := st.Contents[id]; ok {
				_, _ = io.WriteString(stdout, body)
				return 0
			}
		case strings.HasPrefix(rest, "actions/runs?head_sha=") && slurp:
			sha, _, _ := strings.Cut(strings.TrimPrefix(rest, "actions/runs?head_sha="), "&")
			runs := []WorkflowRun{}
			for _, r := range st.Runs {
				if r.HeadSHA == sha {
					runs = append(runs, r)
				}
			}
			return writeJSON([]map[string]any{{"workflow_runs": runs}})
		}
		fmt.Fprintf(stderr, "gh: HTTP 404: Not Found (%s)\n", endpoint)
		return 1
	case len(args) >= 6 && args[0] == "release" && args[1] == "edit":
		tag := args[2]
		rest := strings.Join(args[3:], " ")
		if rest != "--repo "+st.Repo+" --draft=false --latest" {
			fmt.Fprintf(stderr, "fakegh: неожиданные флаги %q\n", rest)
			return 1
		}
		for i := range st.Releases {
			r := &st.Releases[i]
			if r.TagName != tag {
				continue
			}
			if st.PublishIgnored {
				return 0
			}
			r.Draft = false
			if !st.PublishKeepsURL {
				for j := range r.Assets {
					r.Assets[j].URL = "https://github.com/" + st.Repo + "/releases/download/" + tag + "/" + r.Assets[j].Name
				}
			}
			return 0
		}
		fmt.Fprintf(stderr, "release not found: %s\n", tag)
		return 1
	}
	fmt.Fprintf(stderr, "fakegh: неизвестный вызов %q\n", args)
	return 1
}
