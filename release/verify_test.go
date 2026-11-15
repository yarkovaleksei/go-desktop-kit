package release

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/yarkovaleksei/go-desktop-kit/internal/fakegh"
	"github.com/yarkovaleksei/go-desktop-kit/procrun"
	"github.com/yarkovaleksei/go-desktop-kit/updater"
)

func TestMain(m *testing.M) { os.Exit(fakegh.Run(m)) }

const testRepo = "owner/demo"

// fakeRelease — полный выпуск demo версии version: пакеты всех форматов с
// digest, файлы сумм с содержимым; у черновика адреса временные.
func fakeRelease(version string, draft bool) (fakegh.Release, map[int64]string) {
	naming := updater.Naming{App: "demo"}
	tag := "v" + version
	rel := fakegh.Release{ID: 1, TagName: tag, Name: "demo " + version, Draft: draft}
	contents := map[int64]string{}
	sums := map[string]*strings.Builder{}
	id := int64(100)
	add := func(name, body string) int64 {
		id++
		u := "https://github.com/" + testRepo + "/releases/download/" + tag + "/" + name
		if draft {
			u = "https://github.com/" + testRepo + "/releases/download/untagged-1a2b/" + name
		}
		rel.Assets = append(rel.Assets, fakegh.Asset{ID: id, Name: name, Size: int64(len(body)), State: "uploaded", Digest: "sha256:" + sum(body), URL: u})
		return id
	}
	for _, f := range updater.Formats() {
		name, _ := naming.Asset(version, f)
		body := "содержимое " + name
		add(name, body)
		s := naming.Sums(f)
		if sums[s] == nil {
			sums[s] = &strings.Builder{}
		}
		fmt.Fprintf(sums[s], "%s  %s\n", sum(body), name)
	}
	for _, s := range []string{"SHA256SUMS-linux.txt", "SHA256SUMS-macos.txt", "SHA256SUMS-windows.txt"} {
		contents[add(s, sums[s].String())] = sums[s].String()
	}
	return rel, contents
}

func installRelease(t *testing.T, draft bool, edit func(r *fakegh.Release, contents map[int64]string)) *fakegh.GH {
	t.Helper()
	rel, contents := fakeRelease("1.2.3", draft)
	if edit != nil {
		edit(&rel, contents)
	}
	other, _ := fakeRelease("1.2.2", false)
	other.ID = 2
	for i := range other.Assets {
		other.Assets[i].ID += 1000
	}
	return fakegh.Install(t, fakegh.State{Repo: testRepo, Releases: []fakegh.Release{other, rel}, Contents: contents})
}

func asset(r *fakegh.Release, name string) *fakegh.Asset {
	for i := range r.Assets {
		if r.Assets[i].Name == name {
			return &r.Assets[i]
		}
	}
	panic("нет вложения " + name)
}

func verifyOpts() VerifyOptions {
	return VerifyOptions{App: "demo", Repo: testRepo, Version: "1.2.3"}
}

// TestVerify: каждое расхождение даёт свою проблему, полный выпуск проходит.
func TestVerify(t *testing.T) {
	tests := []struct {
		name  string
		draft bool
		edit  func(r *fakegh.Release, contents map[int64]string)
		want  []string // Problems()
	}{
		{name: "полный черновик", draft: true},
		{name: "полный опубликованный"},
		{
			name: "нет файла", draft: true,
			edit: func(r *fakegh.Release, _ map[int64]string) {
				r.Assets = slices.DeleteFunc(r.Assets, func(a fakegh.Asset) bool { return a.Name == "demo-1.2.3.x86_64.rpm" })
			},
			want: []string{"demo-1.2.3.x86_64.rpm: нет в выпуске"},
		},
		{
			name: "state не uploaded", draft: true,
			edit: func(r *fakegh.Release, _ map[int64]string) {
				asset(r, "demo-1.2.3-macos-universal.dmg").State = "starter"
			},
			want: []string{"demo-1.2.3-macos-universal.dmg: state=starter"},
		},
		{
			name: "нет digest", draft: true,
			edit: func(r *fakegh.Release, _ map[int64]string) { asset(r, "demo-1.2.3-windows-amd64.exe").Digest = "" },
			want: []string{"demo-1.2.3-windows-amd64.exe: нет digest SHA-256 в API"},
		},
		{
			name: "digest не SHA-256", draft: true,
			edit: func(r *fakegh.Release, _ map[int64]string) {
				asset(r, "demo-1.2.3-windows-amd64.exe").Digest = "md5:abc"
			},
			want: []string{"demo-1.2.3-windows-amd64.exe: нет digest SHA-256 в API"},
		},
		{
			name: "digest не из 64 знаков", draft: true,
			edit: func(r *fakegh.Release, _ map[int64]string) { asset(r, "demo-1.2.3.x86_64.rpm").Digest = "sha256:abc" },
			want: []string{"demo-1.2.3.x86_64.rpm: нет digest SHA-256 в API"},
		},
		{
			name: "digest не шестнадцатеричный", draft: true,
			edit: func(r *fakegh.Release, _ map[int64]string) {
				asset(r, "demo-1.2.3.x86_64.rpm").Digest = "sha256:" + strings.Repeat("z", 64)
			},
			want: []string{"demo-1.2.3.x86_64.rpm: нет digest SHA-256 в API"},
		},
		{
			name: "расхождение digest", draft: true,
			edit: func(r *fakegh.Release, _ map[int64]string) {
				asset(r, "demo_1.2.3_amd64.deb").Digest = "sha256:" + sum("другие байты")
			},
			want: []string{"demo_1.2.3_amd64.deb: digest не совпадает с SHA256SUMS-linux.txt"},
		},
		{
			name: "лишний файл", draft: true,
			edit: func(r *fakegh.Release, _ map[int64]string) {
				r.Assets = append(r.Assets, fakegh.Asset{ID: 999, Name: "demo-1.2.3.zip", State: "uploaded", Digest: "sha256:" + sum("z")})
			},
			want: []string{"demo-1.2.3.zip: лишний файл"},
		},
		{
			name: "файл сумм не совпадает со своим digest", draft: true,
			edit: func(r *fakegh.Release, c map[int64]string) {
				c[asset(r, "SHA256SUMS-windows.txt").ID] += "\n"
			},
			want: []string{
				"demo-1.2.3-windows-amd64-setup.exe: не сверить: SHA256SUMS-windows.txt: digest не совпадает с содержимым",
				"demo-1.2.3-windows-amd64.exe: не сверить: SHA256SUMS-windows.txt: digest не совпадает с содержимым",
				"SHA256SUMS-windows.txt: digest не совпадает с содержимым",
			},
		},
		{
			name: "нет файла сумм", draft: true,
			edit: func(r *fakegh.Release, _ map[int64]string) {
				r.Assets = slices.DeleteFunc(r.Assets, func(a fakegh.Asset) bool { return a.Name == "SHA256SUMS-macos.txt" })
			},
			want: []string{
				"demo-1.2.3-macos-universal.dmg: не сверить: SHA256SUMS-macos.txt: нет в выпуске",
				"SHA256SUMS-macos.txt: нет в выпуске",
			},
		},
		{
			name: "пакета нет в файле сумм", draft: true,
			edit: func(r *fakegh.Release, c map[int64]string) {
				a := asset(r, "SHA256SUMS-linux.txt")
				lines := strings.SplitAfter(c[a.ID], "\n")
				text := strings.Join(slices.DeleteFunc(lines, func(l string) bool { return strings.Contains(l, ".AppImage") }), "")
				c[a.ID], a.Digest, a.Size = text, "sha256:"+sum(text), int64(len(text))
			},
			want: []string{"demo-1.2.3-x86_64.AppImage: нет в SHA256SUMS-linux.txt"},
		},
		{
			name: "опубликован с временным адресом",
			edit: func(r *fakegh.Release, _ map[int64]string) {
				asset(r, "demo-1.2.3-x86_64.AppImage").URL = "https://github.com/" + testRepo + "/releases/download/untagged-1/demo-1.2.3-x86_64.AppImage"
			},
			want: []string{"demo-1.2.3-x86_64.AppImage: адрес не по тегу: https://github.com/owner/demo/releases/download/untagged-1/demo-1.2.3-x86_64.AppImage"},
		},
		{
			name: "пререлиз", draft: true,
			edit: func(r *fakegh.Release, _ map[int64]string) { r.Prerelease = true },
			want: []string{"выпуск помечен пререлизом: обновление его не увидит"},
		},
		{
			name: "выпуска нет",
			edit: func(r *fakegh.Release, _ map[int64]string) { r.TagName = "v9.9.9" },
			want: []string{"выпуска v1.2.3 нет"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gh := installRelease(t, tt.draft, tt.edit)
			r, err := Verify(context.Background(), GH{Repo: testRepo}, verifyOpts())
			if err != nil {
				t.Fatal(err)
			}
			if got := r.Problems(); strings.Join(got, "\n") != strings.Join(tt.want, "\n") {
				t.Errorf("проблемы:\n%s\nждали:\n%s", strings.Join(got, "\n"), strings.Join(tt.want, "\n"))
			}
			if r.OK() != (len(tt.want) == 0) {
				t.Errorf("OK() = %v при проблемах %q", r.OK(), tt.want)
			}
			if tt.name == "выпуска нет" {
				return
			}
			if r.Draft != tt.draft || len(r.Files) != 10 {
				t.Errorf("черновик %v, файлов %d", r.Draft, len(r.Files))
			}
			// Скачиваются только файлы сумм выпуска v1.2.3, пакеты — никогда.
			st := gh.Load()
			sumsIDs := map[string]bool{}
			for _, a := range st.Releases[1].Assets {
				if strings.HasPrefix(a.Name, "SHA256SUMS-") {
					sumsIDs[fmt.Sprint(a.ID)] = true
				}
			}
			for _, c := range st.Calls {
				if len(c) > 0 && c[0] == "api" && strings.Contains(strings.Join(c, " "), "releases/assets/") {
					id := c[len(c)-1][strings.LastIndex(c[len(c)-1], "/")+1:]
					if !sumsIDs[id] {
						t.Errorf("скачано вложение %s, не файл сумм: %q", id, c)
					}
				}
			}
			if gh.Called("release") {
				t.Error("verify менял выпуск")
			}
		})
	}
}

// TestVerifyFormats: полный состав без части форматов.
func TestVerifyFormats(t *testing.T) {
	installRelease(t, true, func(r *fakegh.Release, _ map[int64]string) {
		r.Assets = slices.DeleteFunc(r.Assets, func(a fakegh.Asset) bool { return strings.HasSuffix(a.Name, ".AppImage") })
	})
	o := verifyOpts()
	r, err := Verify(context.Background(), GH{Repo: testRepo}, o)
	if err != nil {
		t.Fatal(err)
	}
	if r.OK() {
		t.Fatal("без AppImage полный состав сверен")
	}
	// AppImage не входит в состав, но строка в файле сумм остаётся: для
	// сверки это не лишний файл.
	o.Formats = []updater.Format{updater.FormatDeb, updater.FormatRPM, updater.FormatArch, updater.FormatDMG, updater.FormatNSIS, updater.FormatExe}
	if r, err = Verify(context.Background(), GH{Repo: testRepo}, o); err != nil || !r.OK() {
		t.Errorf("состав без AppImage: %v %q", err, r.Problems())
	}
}

// TestVerifyAccessErrors: сбой gh — ошибка, а не отчёт.
func TestVerifyAccessErrors(t *testing.T) {
	gh := installRelease(t, true, nil)
	st := gh.Load()
	st.Fail = true
	gh.Save(st)
	if _, err := Verify(context.Background(), GH{Repo: testRepo}, verifyOpts()); err == nil || !strings.Contains(err.Error(), "HTTP 502") {
		t.Errorf("ошибка %v", err)
	}
	if _, err := Verify(context.Background(), GH{Repo: "не-репозиторий"}, VerifyOptions{App: "demo", Repo: "не-репозиторий", Version: "1.2.3"}); err == nil {
		t.Error("репозиторий без владельца принят")
	}
	if _, err := Verify(context.Background(), GH{Repo: testRepo, Path: "нет-такой-программы"}, verifyOpts()); err == nil {
		t.Error("нет gh — без ошибки")
	}
}

// TestPromote: публикация только после полной сверки и повторная сверка после.
func TestPromote(t *testing.T) {
	ctx := context.Background()

	t.Run("сверка не пройдена", func(t *testing.T) {
		gh := installRelease(t, true, func(r *fakegh.Release, _ map[int64]string) {
			asset(r, "demo-1.2.3-windows-amd64.exe").State = "starter"
		})
		_, after, err := Promote(ctx, GH{Repo: testRepo}, verifyOpts())
		if !errors.Is(err, ErrNotVerified) || !strings.Contains(err.Error(), "до публикации") {
			t.Errorf("ошибка %v", err)
		}
		if after.Tag != "" || gh.Called("release", "edit") {
			t.Error("черновик опубликован без сверки")
		}
		if !gh.Load().Releases[1].Draft {
			t.Error("выпуск больше не черновик")
		}
	})

	t.Run("успех", func(t *testing.T) {
		gh := installRelease(t, true, nil)
		before, after, err := Promote(ctx, GH{Repo: testRepo}, verifyOpts())
		if err != nil {
			t.Fatal(err)
		}
		if !before.Draft || after.Draft || !after.OK() {
			t.Errorf("до: черновик %v; после: черновик %v, %q", before.Draft, after.Draft, after.Problems())
		}
		// Порядок: сверка, публикация, сверка.
		var kinds []string
		for _, c := range gh.Load().Calls {
			switch {
			case c[0] == "release":
				kinds = append(kinds, "publish")
			case strings.Contains(strings.Join(c, " "), "releases?per_page"):
				kinds = append(kinds, "list")
			}
		}
		if strings.Join(kinds, " ") != "list publish list" {
			t.Errorf("вызовы: %q", kinds)
		}
	})

	t.Run("после публикации адреса не по тегу", func(t *testing.T) {
		gh := installRelease(t, true, nil)
		st := gh.Load()
		st.PublishKeepsURL = true
		gh.Save(st)
		_, after, err := Promote(ctx, GH{Repo: testRepo}, verifyOpts())
		if !errors.Is(err, ErrNotVerified) || !strings.Contains(err.Error(), "после публикации") || !strings.Contains(err.Error(), "адрес не по тегу") {
			t.Errorf("ошибка %v", err)
		}
		if after.Tag == "" {
			t.Error("нет отчёта после публикации")
		}
	})

	t.Run("публикация ничего не изменила", func(t *testing.T) {
		gh := installRelease(t, true, nil)
		st := gh.Load()
		st.PublishIgnored = true
		gh.Save(st)
		if _, _, err := Promote(ctx, GH{Repo: testRepo}, verifyOpts()); !errors.Is(err, ErrNotVerified) || !strings.Contains(err.Error(), "остался черновиком") {
			t.Errorf("ошибка %v", err)
		}
	})

	t.Run("уже опубликован", func(t *testing.T) {
		installRelease(t, false, nil)
		if _, after, err := Promote(ctx, GH{Repo: testRepo}, verifyOpts()); err != nil || !after.OK() {
			t.Errorf("%v %q", err, after.Problems())
		}
	})
}

// stubRunner отвечает одним заготовленным результатом.
type stubRunner struct{ res procrun.Result }

func (s stubRunner) Run(context.Context, procrun.Command) (procrun.Result, error) { return s.res, nil }

// TestGHRun: ответ сверх предела и ненулевой код gh — ошибки с понятным текстом.
func TestGHRun(t *testing.T) {
	ctx := context.Background()
	big := GH{Repo: testRepo, Runner: stubRunner{procrun.Result{StdoutTruncated: true, Stdout: []byte("[]")}}}
	if _, err := big.Releases(ctx); err == nil || !strings.Contains(err.Error(), "ответ больше") {
		t.Errorf("обрезанный ответ: %v", err)
	}
	long := GH{Repo: testRepo, Runner: stubRunner{procrun.Result{Stdout: []byte(strings.Repeat("x", maxSums+1))}}}
	if _, err := long.Download(ctx, 1); err == nil || !strings.Contains(err.Error(), "ответ больше") {
		t.Errorf("файл сумм больше предела: %v", err)
	}
	failed := GH{Repo: testRepo, Runner: stubRunner{procrun.Result{Code: 4, Stderr: []byte("gh: To get started with GitHub CLI, please run:  gh auth login\n")}}}
	if err := failed.Publish(ctx, "v1.2.3"); err == nil || !strings.Contains(err.Error(), "gh release edit: код 4: gh: To get started") {
		t.Errorf("ненулевой код: %v", err)
	}
}
