package release

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/yarkovaleksei/go-desktop-kit/updater"
)

// PlanOptions — что смотреть перед выпуском.
type PlanOptions struct {
	Repo     string // owner/name
	Workflow string // имя workflow проверок; пусто — "check"
}

// Commit — коммит, вошедший в будущий выпуск.
type Commit struct {
	Hash    string
	Subject string
}

// PlanReport — состояние перед выпуском. Plan его только читает.
type PlanReport struct {
	Branch     string   // текущая ветка; пусто — HEAD отсоединён
	Head       string   // коммит HEAD
	Dirty      []string // строки git status --porcelain; пусто — дерево чистое
	RemoteHead string   // коммит origin/<Branch> на сервере; пусто — ветки там нет
	Previous   string   // тег последнего опубликованного выпуска; пусто — выпусков нет
	// PreviousInGit — тег Previous есть в локальном Git: только тогда
	// известны коммиты с него.
	PreviousInGit bool
	Commits       []Commit // с Previous до HEAD, старые первыми; без Previous — все
	CI            string   // success, failure, pending или absent
	CIRun         Run      // последний запуск workflow на HEAD
	Drafts        []string // теги черновиков
	Next          string   // предлагаемая версия: следующий patch, без выпусков — 0.1.0
}

// Clean — рабочее дерево без изменений.
func (r PlanReport) Clean() bool { return len(r.Dirty) == 0 }

// Pushed — HEAD совпадает с веткой на сервере.
func (r PlanReport) Pushed() bool { return r.RemoteHead != "" && r.RemoteHead == r.Head }

// Ready — к выпуску можно переходить: дерево чистое, HEAD отправлен, CI
// на нём зелёный.
func (r PlanReport) Ready() bool { return r.Clean() && r.Pushed() && r.CI == "success" }

// Plan собирает состояние перед выпуском: прежний выпуск, коммиты с него,
// чистоту дерева, совпадение HEAD с веткой на сервере, состояние workflow
// проверок на HEAD и предлагаемую версию. Ни Git, ни GitHub не меняет.
func Plan(ctx context.Context, gh GitHub, git Git, o PlanOptions) (PlanReport, error) {
	var r PlanReport
	if err := CheckRepo(o.Repo); err != nil {
		return r, err
	}
	workflow := o.Workflow
	if workflow == "" {
		workflow = "check"
	}

	var err error
	if r.Head, err = git.run(ctx, "rev-parse", "HEAD"); err != nil {
		return r, err
	}
	// symbolic-ref завершается с кодом 1 при отсоединённом HEAD: это не ошибка.
	if branch, err := git.run(ctx, "symbolic-ref", "--short", "-q", "HEAD"); err == nil {
		r.Branch = branch
	}
	status, err := git.run(ctx, "-c", "core.quotePath=false", "status", "--porcelain")
	if err != nil {
		return r, err
	}
	if status != "" {
		r.Dirty = strings.Split(status, "\n")
	}
	if r.Branch != "" {
		out, err := git.run(ctx, "ls-remote", "origin", "refs/heads/"+r.Branch)
		if err != nil {
			return r, err
		}
		r.RemoteHead, _, _ = strings.Cut(out, "\t")
	}

	releases, err := gh.Releases(ctx)
	if err != nil {
		return r, err
	}
	for _, rel := range releases {
		version, ok := strings.CutPrefix(rel.TagName, "v")
		switch {
		case rel.Draft:
			r.Drafts = append(r.Drafts, rel.TagName)
		case !ok || rel.Prerelease || CheckVersion(version) != nil:
		case r.Previous == "" || updater.Newer(version, strings.TrimPrefix(r.Previous, "v")):
			r.Previous = rel.TagName
		}
	}
	sort.Strings(r.Drafts)
	r.Next = "0.1.0"
	if r.Previous != "" {
		r.Next = nextPatch(strings.TrimPrefix(r.Previous, "v"))
	}

	rng := []string{"HEAD"}
	if r.Previous != "" {
		if _, err := git.run(ctx, "rev-parse", "-q", "--verify", "refs/tags/"+r.Previous+"^{commit}"); err == nil {
			r.PreviousInGit = true
			rng = []string{r.Previous + "..HEAD"}
		} else {
			rng = nil // без тега граница выпуска неизвестна
		}
	}
	if rng != nil {
		log, err := git.run(ctx, append([]string{"log", "--reverse", "--format=%H%x00%s"}, rng...)...)
		if err != nil {
			return r, err
		}
		for _, line := range strings.Split(log, "\n") {
			if hash, subject, ok := strings.Cut(line, "\x00"); ok {
				r.Commits = append(r.Commits, Commit{hash, subject})
			}
		}
	}

	runs, err := gh.Runs(ctx, r.Head)
	if err != nil {
		return r, err
	}
	r.CIRun, r.CI = latestRun(runs, workflow, r.Head)
	return r, nil
}

// latestRun — последний запуск workflow на коммите и его состояние.
func latestRun(runs []Run, workflow, sha string) (Run, string) {
	var own []Run
	for _, run := range runs {
		if run.Name == workflow && run.HeadSHA == sha {
			own = append(own, run)
		}
	}
	if len(own) == 0 {
		return Run{}, "absent"
	}
	sort.Slice(own, func(i, j int) bool {
		if own[i].ID != own[j].ID {
			return own[i].ID > own[j].ID
		}
		return own[i].RunAttempt > own[j].RunAttempt
	})
	switch last := own[0]; {
	case last.Status != "completed":
		return last, "pending"
	case last.Conclusion == "success":
		return last, "success"
	default:
		return last, "failure"
	}
}

// nextPatch — версия X.Y.(Z+1).
func nextPatch(v string) string {
	parts := strings.Split(v, ".")
	z, _ := strconv.Atoi(parts[2])
	return fmt.Sprintf("%s.%s.%d", parts[0], parts[1], z+1)
}
