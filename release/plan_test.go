package release

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yarkovaleksei/go-desktop-kit/internal/fakegh"
)

// isolateGit отвязывает git от настроек машины: подпись, хуки и алиасы
// пользователя не влияют на тест.
func isolateGit(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_AUTHOR_NAME", "Тест")
	t.Setenv("GIT_AUTHOR_EMAIL", "test@example.invalid")
	t.Setenv("GIT_COMMITTER_NAME", "Тест")
	t.Setenv("GIT_COMMITTER_EMAIL", "test@example.invalid")
	t.Setenv("GIT_TERMINAL_PROMPT", "0")
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

func commit(t *testing.T, dir, file, subject string) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, file), []byte(subject+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "add", file)
	git(t, dir, "commit", "-q", "-m", subject)
	return git(t, dir, "rev-parse", "HEAD")
}

// repoWithOrigin — рабочая копия с временным origin: выпуск v0.1.0 на
// первом коммите, после него ещё два, всё отправлено.
func repoWithOrigin(t *testing.T) (work string, shas []string) {
	t.Helper()
	isolateGit(t)
	base := t.TempDir()
	origin, work := filepath.Join(base, "origin.git"), filepath.Join(base, "work")
	git(t, base, "init", "-q", "--bare", "-b", "main", origin)
	git(t, base, "init", "-q", "-b", "main", work)
	git(t, work, "remote", "add", "origin", origin)
	shas = append(shas, commit(t, work, "a.txt", "Первый"))
	git(t, work, "tag", "-a", "v0.1.0", "-m", "v0.1.0")
	shas = append(shas, commit(t, work, "b.txt", "Второй"))
	shas = append(shas, commit(t, work, "c.txt", "Третий"))
	git(t, work, "push", "-q", "origin", "main", "--tags")
	return work, shas
}

func releasesState(head string) fakegh.State {
	return fakegh.State{
		Repo: testRepo,
		Releases: []fakegh.Release{
			{ID: 1, TagName: "v0.1.0"},
			{ID: 2, TagName: "v0.0.9"},
			{ID: 3, TagName: "v0.2.0", Draft: true},
			{ID: 4, TagName: "v0.3.0-rc1"},
			{ID: 5, TagName: "v0.3.0", Prerelease: true},
			{ID: 6, TagName: "nightly"},
		},
		Runs: []fakegh.WorkflowRun{
			{ID: 10, Name: "check", HeadSHA: head, Status: "completed", Conclusion: "failure", RunAttempt: 1},
			{ID: 10, Name: "check", HeadSHA: head, Status: "completed", Conclusion: "success", RunAttempt: 2, URL: "https://github.com/owner/demo/actions/runs/10"},
			{ID: 11, Name: "docs", HeadSHA: head, Status: "in_progress"},
		},
	}
}

// snapshot — то, что plan не должен менять: статус, ссылки и HEAD.
func snapshot(t *testing.T, dir string) string {
	return git(t, dir, "status", "--porcelain", "--branch") + "\n" +
		git(t, dir, "for-each-ref") + "\n" + git(t, dir, "rev-parse", "HEAD")
}

func TestPlan(t *testing.T) {
	work, shas := repoWithOrigin(t)
	gh := fakegh.Install(t, releasesState(shas[2]))
	before := snapshot(t, work)
	r, err := Plan(context.Background(), GH{Repo: testRepo}, Git{Dir: work}, PlanOptions{Repo: testRepo})
	if err != nil {
		t.Fatal(err)
	}
	if after := snapshot(t, work); after != before {
		t.Errorf("plan изменил репозиторий:\n%s\n---\n%s", before, after)
	}
	for _, c := range gh.Load().Calls {
		if c[0] != "api" || strings.Contains(strings.Join(c, " "), "--method") {
			t.Errorf("plan менял GitHub: %q", c)
		}
	}

	if r.Branch != "main" || r.Head != shas[2] || !r.Clean() || r.RemoteHead != shas[2] || !r.Pushed() {
		t.Errorf("ветка %q, HEAD %s, чисто %v, на сервере %s", r.Branch, r.Head, r.Clean(), r.RemoteHead)
	}
	if r.Previous != "v0.1.0" || !r.PreviousInGit {
		t.Errorf("прежний выпуск %q, тег в Git %v", r.Previous, r.PreviousInGit)
	}
	if len(r.Commits) != 2 || r.Commits[0] != (Commit{shas[1], "Второй"}) || r.Commits[1] != (Commit{shas[2], "Третий"}) {
		t.Errorf("коммиты %+v", r.Commits)
	}
	if r.CI != "success" || r.CIRun.RunAttempt != 2 || r.CIRun.URL == "" {
		t.Errorf("CI %s, запуск %+v", r.CI, r.CIRun)
	}
	if strings.Join(r.Drafts, ",") != "v0.2.0" || r.Next != "0.1.1" || !r.Ready() {
		t.Errorf("черновики %q, следующая %s, готово %v", r.Drafts, r.Next, r.Ready())
	}
}

func TestPlanNotReady(t *testing.T) {
	work, shas := repoWithOrigin(t)
	head := commit(t, work, "d.txt", "Не отправлен")
	if err := os.WriteFile(filepath.Join(work, "грязь.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	st := releasesState(head)
	st.Runs = nil
	fakegh.Install(t, st)
	r, err := Plan(context.Background(), GH{Repo: testRepo}, Git{Dir: work}, PlanOptions{Repo: testRepo})
	if err != nil {
		t.Fatal(err)
	}
	if r.Clean() || len(r.Dirty) != 1 || r.Dirty[0] != "?? грязь.txt" {
		t.Errorf("грязное дерево: %q", r.Dirty)
	}
	if r.Pushed() || r.RemoteHead != shas[2] || r.CI != "absent" || r.Ready() || len(r.Commits) != 3 {
		t.Errorf("отправлено %v (%s), CI %s, готово %v, коммитов %d", r.Pushed(), r.RemoteHead, r.CI, r.Ready(), len(r.Commits))
	}
}

func TestPlanEdgeCases(t *testing.T) {
	ctx := context.Background()

	t.Run("выпусков нет", func(t *testing.T) {
		work, shas := repoWithOrigin(t)
		fakegh.Install(t, fakegh.State{Repo: testRepo})
		r, err := Plan(ctx, GH{Repo: testRepo}, Git{Dir: work}, PlanOptions{Repo: testRepo})
		if err != nil {
			t.Fatal(err)
		}
		if r.Previous != "" || r.Next != "0.1.0" || len(r.Commits) != len(shas) {
			t.Errorf("прежний %q, следующая %s, коммитов %d", r.Previous, r.Next, len(r.Commits))
		}
	})

	t.Run("тега прежнего выпуска нет локально", func(t *testing.T) {
		work, _ := repoWithOrigin(t)
		git(t, work, "tag", "-d", "v0.1.0")
		fakegh.Install(t, releasesState("нет"))
		r, err := Plan(ctx, GH{Repo: testRepo}, Git{Dir: work}, PlanOptions{Repo: testRepo})
		if err != nil {
			t.Fatal(err)
		}
		if r.Previous != "v0.1.0" || r.PreviousInGit || r.Commits != nil {
			t.Errorf("прежний %q, в Git %v, коммиты %v", r.Previous, r.PreviousInGit, r.Commits)
		}
	})

	t.Run("отсоединённый HEAD и ветки нет на сервере", func(t *testing.T) {
		work, shas := repoWithOrigin(t)
		git(t, work, "checkout", "-q", shas[1])
		fakegh.Install(t, releasesState(shas[1]))
		r, err := Plan(ctx, GH{Repo: testRepo}, Git{Dir: work}, PlanOptions{Repo: testRepo})
		if err != nil {
			t.Fatal(err)
		}
		if r.Branch != "" || r.Pushed() || r.Ready() {
			t.Errorf("ветка %q, отправлено %v", r.Branch, r.Pushed())
		}
		git(t, work, "checkout", "-q", "-b", "feature")
		r, err = Plan(ctx, GH{Repo: testRepo}, Git{Dir: work}, PlanOptions{Repo: testRepo})
		if err != nil {
			t.Fatal(err)
		}
		if r.Branch != "feature" || r.RemoteHead != "" || r.Pushed() {
			t.Errorf("ветка %q, на сервере %q", r.Branch, r.RemoteHead)
		}
	})

	t.Run("новейший выпуск по числам", func(t *testing.T) {
		work, _ := repoWithOrigin(t)
		fakegh.Install(t, fakegh.State{Repo: testRepo, Releases: []fakegh.Release{{TagName: "v0.9.0"}, {TagName: "v0.10.0"}, {TagName: "v0.2.0"}}})
		r, err := Plan(ctx, GH{Repo: testRepo}, Git{Dir: work}, PlanOptions{Repo: testRepo, Workflow: "ci"})
		if err != nil {
			t.Fatal(err)
		}
		if r.Previous != "v0.10.0" || r.Next != "0.10.1" || r.CI != "absent" {
			t.Errorf("прежний %q, следующая %s, CI %s", r.Previous, r.Next, r.CI)
		}
	})

	t.Run("ошибки доступа", func(t *testing.T) {
		work, _ := repoWithOrigin(t)
		gh := fakegh.Install(t, fakegh.State{Repo: testRepo, Fail: true})
		if _, err := Plan(ctx, GH{Repo: testRepo}, Git{Dir: work}, PlanOptions{Repo: testRepo}); err == nil {
			t.Error("сбой gh без ошибки")
		}
		gh.Save(fakegh.State{Repo: testRepo})
		if _, err := Plan(ctx, GH{Repo: testRepo}, Git{Dir: t.TempDir()}, PlanOptions{Repo: testRepo}); err == nil {
			t.Error("не репозиторий Git — без ошибки")
		}
		if _, err := Plan(ctx, GH{Repo: "x"}, Git{Dir: work}, PlanOptions{Repo: "x"}); err == nil {
			t.Error("репозиторий без владельца принят")
		}
	})
}

func TestLatestRun(t *testing.T) {
	const sha = "abc"
	tests := []struct {
		name string
		runs []Run
		want string
		id   int64
	}{
		{"нет запусков", nil, "absent", 0},
		{"только чужой workflow", []Run{{ID: 1, Name: "docs", HeadSHA: sha, Status: "completed", Conclusion: "success"}}, "absent", 0},
		{"только другой коммит", []Run{{ID: 1, Name: "check", HeadSHA: "def", Status: "completed", Conclusion: "success"}}, "absent", 0},
		{"идёт", []Run{{ID: 1, Name: "check", HeadSHA: sha, Status: "in_progress"}}, "pending", 1},
		{"упал", []Run{{ID: 1, Name: "check", HeadSHA: sha, Status: "completed", Conclusion: "failure"}}, "failure", 1},
		{"отменён", []Run{{ID: 1, Name: "check", HeadSHA: sha, Status: "completed", Conclusion: "cancelled"}}, "failure", 1},
		{"новый запуск важнее старого", []Run{
			{ID: 1, Name: "check", HeadSHA: sha, Status: "completed", Conclusion: "success"},
			{ID: 2, Name: "check", HeadSHA: sha, Status: "completed", Conclusion: "failure"},
		}, "failure", 2},
		{"повтор важнее первой попытки", []Run{
			{ID: 3, Name: "check", HeadSHA: sha, Status: "completed", Conclusion: "success", RunAttempt: 2},
			{ID: 3, Name: "check", HeadSHA: sha, Status: "completed", Conclusion: "failure", RunAttempt: 1},
		}, "success", 3},
	}
	for _, tt := range tests {
		run, got := latestRun(tt.runs, "check", sha)
		if got != tt.want || run.ID != tt.id {
			t.Errorf("%s: %s (%d), ждали %s (%d)", tt.name, got, run.ID, tt.want, tt.id)
		}
	}
}

// TestPlanReportZero: пустой отчёт не считается готовым к выпуску.
func TestPlanReportZero(t *testing.T) {
	var r PlanReport
	if r.Pushed() || r.Ready() {
		t.Errorf("пустой отчёт: отправлено %v, готово %v", r.Pushed(), r.Ready())
	}
}
