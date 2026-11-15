package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yarkovaleksei/go-desktop-kit/internal/fakegh"
	"github.com/yarkovaleksei/go-desktop-kit/updater"
)

func runRelkit(args ...string) (code int, stdout, stderr string) {
	var out, errOut bytes.Buffer
	code = run(args, &out, &errOut)
	return code, out.String(), errOut.String()
}

// TestNamesEqualsNamingAll: `relkit names` печатает ровно updater.Naming.All.
func TestNamesEqualsNamingAll(t *testing.T) {
	for _, tt := range []struct {
		formats string
		list    []updater.Format
	}{
		{"", updater.Formats()},
		{"deb,rpm,arch,nsis,dmg", []updater.Format{updater.FormatDeb, updater.FormatRPM, updater.FormatArch, updater.FormatNSIS, updater.FormatDMG}},
		{"exe", []updater.Format{updater.FormatExe}},
	} {
		args := []string{"names", "-app", "demo", "-version", "1.2.3"}
		if tt.formats != "" {
			args = append(args, "-formats", tt.formats)
		}
		code, out, errOut := runRelkit(args...)
		want := strings.Join(updater.Naming{App: "demo"}.All("1.2.3", tt.list), "\n") + "\n"
		if code != 0 || out != want {
			t.Errorf("%q: код %d, вывод:\n%s\nждали:\n%s\nstderr: %s", tt.formats, code, out, want, errOut)
		}
	}
}

// TestHelpListsCommands: справка перечисляет все команды.
func TestHelpListsCommands(t *testing.T) {
	for _, arg := range []string{"-help", "-h", "--help", "help"} {
		code, out, _ := runRelkit(arg)
		if code != 0 {
			t.Errorf("%s: код %d", arg, code)
		}
		for _, c := range commands() {
			if !strings.Contains(out, "  "+c.name+" ") {
				t.Errorf("%s: в справке нет команды %s:\n%s", arg, c.name, out)
			}
		}
	}
}

func TestArgumentErrors(t *testing.T) {
	tests := []struct {
		args   []string
		code   int
		stderr string
	}{
		{nil, 2, "Использование: relkit"},
		{[]string{"publish"}, 2, `неизвестная команда "publish"`},
		{[]string{"names", "-bogus"}, 2, "flag provided but not defined"},
		{[]string{"names", "-app", "demo", "-version", "1.2.3", "лишнее"}, 2, "лишние аргументы: лишнее"},
		{[]string{"names", "-help"}, 0, "-formats"},
		{[]string{"collect", "-help"}, 0, "-from"},
		{[]string{"names", "-app", "demo", "-version", "v1.2.3"}, 1, "relkit names: версия"},
		{[]string{"names", "-app", "demo", "-version", "1.2.3", "-formats", "snap"}, 1, `формат "snap" неизвестен`},
		{[]string{"collect", "-app", "demo", "-version", "1.2.3", "-os", "linux", "-formats", "snap"}, 1, `relkit collect: формат "snap"`},
	}
	for _, tt := range tests {
		code, out, errOut := runRelkit(tt.args...)
		if code != tt.code || !strings.Contains(errOut, tt.stderr) {
			t.Errorf("%q: код %d, stderr %q; ждали %d и %q", tt.args, code, errOut, tt.code, tt.stderr)
		}
		if tt.code != 0 && out != "" {
			t.Errorf("%q: при ошибке stdout не пуст: %q", tt.args, out)
		}
	}
}

// TestCollect: команда собирает выпуск и печатает суммы и пути.
func TestCollect(t *testing.T) {
	dir := t.TempDir()
	bin, dist := filepath.Join(dir, "bin"), filepath.Join(dir, "dist")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"demo-amd64-installer.exe", "demo.exe"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	code, out, errOut := runRelkit("collect", "-app", "demo", "-os", "windows", "-version", "1.2.3", "-from", bin, "-to", dist)
	if code != 0 {
		t.Fatalf("код %d: %s", code, errOut)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	want := []string{"demo-1.2.3-windows-amd64-setup.exe", "demo-1.2.3-windows-amd64.exe", "SHA256SUMS-windows.txt"}
	if len(lines) != len(want) {
		t.Fatalf("вывод:\n%s", out)
	}
	for i, l := range lines {
		sum, path, _ := strings.Cut(l, "  ")
		if len(sum) != 64 || path != filepath.ToSlash(filepath.Join(dist, want[i])) {
			t.Errorf("строка %d: %q", i, l)
		}
	}
	sums, err := os.ReadFile(filepath.Join(dist, "SHA256SUMS-windows.txt"))
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range lines[:2] {
		s, path, _ := strings.Cut(l, "  ")
		if got, ok := updater.ParseSums(string(sums), filepath.Base(path)); !ok || got != s {
			t.Errorf("%s: в файле сумм %q, напечатано %q", path, got, s)
		}
	}

	// Нет пакета — код 1 и имя пакета в ошибке.
	if err := os.Remove(filepath.Join(bin, "demo.exe")); err != nil {
		t.Fatal(err)
	}
	code, _, errOut = runRelkit("collect", "-app", "demo", "-os", "windows", "-version", "1.2.3", "-from", bin, "-to", dist)
	if code != 1 || !strings.Contains(errOut, "пакет demo-1.2.3-windows-amd64.exe не найден") {
		t.Errorf("код %d, stderr %q", code, errOut)
	}
}

// TestCollectDefaults: по умолчанию пакеты берутся из bin и кладутся в dist.
func TestCollectDefaults(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.Mkdir("bin", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join("bin", "demo.dmg"), []byte("dmg"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := runRelkit("collect", "-app", "demo", "-os", "darwin", "-version", "1.2.3")
	if code != 0 {
		t.Fatalf("код %d: %s", code, errOut)
	}
	if !strings.Contains(out, "  dist/demo-1.2.3-macos-universal.dmg\n") || !strings.Contains(out, "  dist/SHA256SUMS-macos.txt\n") {
		t.Errorf("вывод:\n%s", out)
	}
}

func TestMain(m *testing.M) { os.Exit(fakegh.Run(m)) }

// macosRelease — выпуск demo 1.2.3 из одного dmg и его файла сумм.
func macosRelease(draft bool) fakegh.State {
	const repo = "owner/demo"
	dmg, sums := "demo-1.2.3-macos-universal.dmg", "SHA256SUMS-macos.txt"
	hash := func(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }
	sumsText := hash("dmg") + "  " + dmg + "\n"
	dir := "v1.2.3"
	if draft {
		dir = "untagged-1"
	}
	u := "https://github.com/" + repo + "/releases/download/" + dir + "/"
	return fakegh.State{
		Repo: repo,
		Releases: []fakegh.Release{{ID: 1, TagName: "v1.2.3", Draft: draft, Assets: []fakegh.Asset{
			{ID: 11, Name: dmg, Size: 3, State: "uploaded", Digest: "sha256:" + hash("dmg"), URL: u + dmg},
			{ID: 12, Name: sums, Size: int64(len(sumsText)), State: "uploaded", Digest: "sha256:" + hash(sumsText), URL: u + sums},
		}}},
		Contents: map[int64]string{12: sumsText},
	}
}

func TestVerifyCommand(t *testing.T) {
	args := []string{"verify", "-app", "demo", "-repo", "owner/demo", "-version", "1.2.3", "-formats", "dmg"}
	gh := fakegh.Install(t, macosRelease(true))
	code, out, errOut := runRelkit(args...)
	if code != 0 || !strings.Contains(out, "demo-1.2.3-macos-universal.dmg  ok\n") || !strings.Contains(out, "Выпуск v1.2.3: черновик; сверка пройдена") {
		t.Errorf("код %d\n%s%s", code, out, errOut)
	}

	st := gh.Load()
	st.Releases[0].Assets[0].State = "starter"
	gh.Save(st)
	code, out, _ = runRelkit(args...)
	if code != 1 || !strings.Contains(out, "state=starter") || !strings.Contains(out, "сверка не пройдена") {
		t.Errorf("код %d\n%s", code, out)
	}

	st.Fail = true
	gh.Save(st)
	if code, _, errOut = runRelkit(args...); code != 1 || !strings.Contains(errOut, "relkit verify: gh api") {
		t.Errorf("код %d, stderr %q", code, errOut)
	}
}

func TestPromoteCommand(t *testing.T) {
	args := []string{"promote", "-app", "demo", "-repo", "owner/demo", "-version", "1.2.3", "-formats", "dmg"}

	broken := macosRelease(true)
	broken.Releases[0].Assets[1].Digest = ""
	gh := fakegh.Install(t, broken)
	code, out, errOut := runRelkit(args...)
	if code != 1 || gh.Called("release", "edit") || !strings.Contains(errOut, "до публикации") || strings.Contains(out, "После публикации") {
		t.Errorf("код %d, опубликовано %v\n%s%s", code, gh.Called("release", "edit"), out, errOut)
	}

	gh.Save(macosRelease(true))
	code, out, errOut = runRelkit(args...)
	if code != 0 || !strings.Contains(out, "До публикации:") || !strings.Contains(out, "Выпуск v1.2.3: опубликован; сверка пройдена") {
		t.Errorf("код %d\n%s%s", code, out, errOut)
	}
}

func TestPlanCommand(t *testing.T) {
	for k, v := range map[string]string{
		"GIT_CONFIG_GLOBAL": os.DevNull, "GIT_CONFIG_NOSYSTEM": "1", "GIT_TERMINAL_PROMPT": "0",
		"GIT_AUTHOR_NAME": "Тест", "GIT_AUTHOR_EMAIL": "t@example.invalid",
		"GIT_COMMITTER_NAME": "Тест", "GIT_COMMITTER_EMAIL": "t@example.invalid",
	} {
		t.Setenv(k, v)
	}
	work := t.TempDir()
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"commit", "-q", "--allow-empty", "-m", "Первый"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = work
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	fakegh.Install(t, fakegh.State{Repo: "owner/demo"})
	// origin нет: plan не может сверить ветку с сервером и сообщает ошибку.
	if code, _, errOut := runRelkit("plan", "-repo", "owner/demo", "-dir", work); code != 1 || !strings.Contains(errOut, "relkit plan: git ls-remote") {
		t.Errorf("без origin: код %d, %q", code, errOut)
	}
	origin := filepath.Join(t.TempDir(), "origin.git")
	for _, args := range [][]string{{"init", "-q", "--bare", origin}, {"-C", work, "remote", "add", "origin", origin}, {"-C", work, "push", "-q", "origin", "main"}} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	code, out, errOut := runRelkit("plan", "-repo", "owner/demo", "-dir", work)
	for _, want := range []string{
		"Ветка: main\n", "Дерево: чистое\n", "На сервере: origin/main совпадает с HEAD\n", "Прежний выпуск: нет\n",
		"Коммиты с прежнего выпуска (1):\n", " Первый\n", "CI (check) на HEAD: absent\n", "Предлагаемая версия: 0.1.0\n", "Готово к выпуску: нет\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("в выводе нет %q", want)
		}
	}
	if code != 0 {
		t.Errorf("код %d: %s", code, errOut)
	}
}
