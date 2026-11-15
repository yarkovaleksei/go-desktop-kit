package release

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/yarkovaleksei/go-desktop-kit/procrun"
)

// Release, Asset и Run — поля ответов GitHub API, которые нужны выпуску.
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
	Digest string `json:"digest"` // sha256:<hex>; GitHub считает его сам после загрузки
	URL    string `json:"browser_download_url"`
}

type Run struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Event      string `json:"event"`
	HeadSHA    string `json:"head_sha"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	RunAttempt int    `json:"run_attempt"`
	URL        string `json:"html_url"`
}

// GitHub — операции выпуска на GitHub. Реализация по умолчанию — [GH]; в
// тестах её можно подменить.
type GitHub interface {
	// Releases — все выпуски репозитория, черновики тоже.
	Releases(ctx context.Context) ([]Release, error)
	// Download — содержимое вложения; для файлов сумм, пакеты не скачиваются.
	Download(ctx context.Context, assetID int64) ([]byte, error)
	// Runs — запуски workflow на коммите sha.
	Runs(ctx context.Context, sha string) ([]Run, error)
	// Publish публикует выпуск tag и делает его latest.
	Publish(ctx context.Context, tag string) error
}

var repoName = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)

// CheckRepo проверяет репозиторий вида owner/name.
func CheckRepo(repo string) error {
	if !repoName.MatchString(repo) {
		return fmt.Errorf("репозиторий %q: нужен owner/name", repo)
	}
	return nil
}

// Пределы ответов gh: список выпусков и файл сумм (как в updater).
const (
	maxAPI  = 32 << 20
	maxSums = 64 << 10
)

// GH ходит в GitHub через GitHub CLI: вход и токен — забота gh, relkit
// их не читает.
type GH struct {
	Repo    string         // owner/name
	Path    string         // программа gh; пусто — "gh" из PATH
	Runner  procrun.Runner // nil — procrun.Exec
	Timeout time.Duration  // на один вызов; 0 — две минуты
}

func (g GH) run(ctx context.Context, limit int64, args ...string) ([]byte, error) {
	path, runner, timeout := g.Path, g.Runner, g.Timeout
	if path == "" {
		path = "gh"
	}
	if runner == nil {
		runner = procrun.Exec{}
	}
	if timeout == 0 {
		timeout = 2 * time.Minute
	}
	res, err := runner.Run(ctx, procrun.Command{
		Path: path, Args: args, Timeout: timeout,
		StdoutLimit: limit + 1, StderrLimit: 4 << 10,
	})
	call := "gh " + strings.Join(args[:min(2, len(args))], " ")
	switch {
	case err != nil:
		return nil, fmt.Errorf("%s: %w", call, err)
	case res.Code != 0:
		return nil, fmt.Errorf("%s: код %d: %s", call, res.Code, strings.TrimSpace(string(res.Stderr)))
	case res.StdoutTruncated || int64(len(res.Stdout)) > limit:
		return nil, fmt.Errorf("%s: ответ больше %d байт", call, limit)
	}
	return res.Stdout, nil
}

// Releases читает все страницы списка выпусков.
func (g GH) Releases(ctx context.Context) ([]Release, error) {
	out, err := g.run(ctx, maxAPI, "api", "repos/"+g.Repo+"/releases?per_page=100", "--paginate", "--slurp")
	if err != nil {
		return nil, err
	}
	var pages [][]Release
	if err := json.Unmarshal(out, &pages); err != nil {
		return nil, fmt.Errorf("ответ gh api releases: %w", err)
	}
	var all []Release
	for _, p := range pages {
		all = append(all, p...)
	}
	return all, nil
}

// Download читает вложение через API: адрес browser_download_url у черновика
// недоступен.
func (g GH) Download(ctx context.Context, assetID int64) ([]byte, error) {
	return g.run(ctx, maxSums, "api", "-H", "Accept: application/octet-stream",
		"repos/"+g.Repo+"/releases/assets/"+strconv.FormatInt(assetID, 10))
}

// Runs читает запуски workflow на коммите.
func (g GH) Runs(ctx context.Context, sha string) ([]Run, error) {
	out, err := g.run(ctx, maxAPI, "api", "repos/"+g.Repo+"/actions/runs?head_sha="+sha+"&per_page=100", "--paginate", "--slurp")
	if err != nil {
		return nil, err
	}
	var pages []struct {
		WorkflowRuns []Run `json:"workflow_runs"`
	}
	if err := json.Unmarshal(out, &pages); err != nil {
		return nil, fmt.Errorf("ответ gh api actions/runs: %w", err)
	}
	var all []Run
	for _, p := range pages {
		all = append(all, p.WorkflowRuns...)
	}
	return all, nil
}

// Publish снимает с выпуска признак черновика и делает его latest.
func (g GH) Publish(ctx context.Context, tag string) error {
	_, err := g.run(ctx, maxAPI, "release", "edit", tag, "--repo", g.Repo, "--draft=false", "--latest")
	return err
}

// Git выполняет команды git в рабочей копии.
type Git struct {
	Dir    string         // рабочая копия; пусто — текущий каталог
	Runner procrun.Runner // nil — procrun.Exec
}

// run выполняет git и возвращает stdout без завершающих пробелов.
func (g Git) run(ctx context.Context, args ...string) (string, error) {
	runner := g.Runner
	if runner == nil {
		runner = procrun.Exec{}
	}
	res, err := runner.Run(ctx, procrun.Command{
		Path: "git", Args: args, Dir: g.Dir, Timeout: time.Minute,
		StdoutLimit: maxAPI, StderrLimit: 4 << 10,
	})
	switch {
	case err != nil:
		return "", fmt.Errorf("git %s: %w", strings.Join(args[:min(2, len(args))], " "), err)
	case res.Code != 0:
		return "", fmt.Errorf("git %s: код %d: %s", strings.Join(args[:min(2, len(args))], " "), res.Code, strings.TrimSpace(string(res.Stderr)))
	}
	return strings.TrimRight(string(res.Stdout), " \t\r\n"), nil
}
