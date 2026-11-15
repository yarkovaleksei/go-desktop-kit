package updater

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeOpener записывает действия системы: «reveal <имя файла>».
type fakeOpener struct {
	mu    sync.Mutex
	calls []string
	err   error
}

func (o *fakeOpener) record(how, path string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.calls = append(o.calls, how+" "+filepath.Base(path))
	return o.err
}

func (o *fakeOpener) Reveal(_ context.Context, p string) error { return o.record("reveal", p) }
func (o *fakeOpener) Open(_ context.Context, p string) error   { return o.record("open", p) }
func (o *fakeOpener) Run(_ context.Context, p string) error    { return o.record("run", p) }

func (o *fakeOpener) list() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.Clone(o.calls)
}

// newManager — Manager на подставном GitHub; каталог загрузок временный.
func newManager(t *testing.T, g *fakeGitHub, f Format, current string, onChange func(Status)) (*Manager, *fakeOpener, string) {
	t.Helper()
	op := &fakeOpener{}
	dir := filepath.Join(t.TempDir(), "updates")
	m := New(Options{App: "demo", Repo: fakeRepo, Current: current, Format: f, Dir: dir, Client: g.client(), Opener: op, OnChange: onChange, Log: slog.New(slog.DiscardHandler)})
	t.Cleanup(m.Close)
	return m, op, dir
}

func errCode(st Status) string {
	if st.Error == nil {
		return ""
	}
	return st.Error.Code
}

func noParts(t *testing.T, dir string) {
	t.Helper()
	if parts, _ := filepath.Glob(filepath.Join(dir, "*", "*.part")); len(parts) != 0 {
		t.Errorf("остались недокачанные файлы: %v", parts)
	}
}

func TestUpdateFlow(t *testing.T) {
	for _, tt := range []struct {
		format  Format
		install Install
		call    string
		command string
	}{
		{FormatDeb, InstallCommand, "reveal demo_0.7.0_amd64.deb", "sudo apt install "},
		{FormatRPM, InstallCommand, "reveal demo-0.7.0.x86_64.rpm", "sudo dnf install "},
		{FormatArch, InstallCommand, "reveal demo-0.7.0-x86_64.pkg.tar.zst", "sudo pacman -U "},
		{FormatDMG, InstallOpen, "open demo-0.7.0-macos-universal.dmg", ""},
		{FormatNSIS, InstallRun, "run demo-0.7.0-windows-amd64-setup.exe", ""},
		{FormatExe, InstallReveal, "reveal demo-0.7.0-windows-amd64.exe", ""}, // D-035: показ папки, не запуск
	} {
		t.Run(string(tt.format), func(t *testing.T) {
			ctx := context.Background()
			body := []byte("пакет " + string(tt.format))
			files := releaseFiles(tt.format, "0.7.0", body)
			files["demo_0.7.0_arm64.deb"] = []byte("чужая архитектура")
			g := newFakeGitHub(t, "v0.7.0", files)
			var mu sync.Mutex
			var seen []Status
			var m *Manager
			m, op, dir := newManager(t, g, tt.format, "0.6.0", func(st Status) {
				_ = m.Status() // OnChange вызывается вне замка: иначе здесь была бы взаимоблокировка
				mu.Lock()
				seen = append(seen, st)
				mu.Unlock()
			})
			if st := m.Status(); st.State != StateIdle || st.Format != tt.format || st.Current != "0.6.0" {
				t.Fatalf("начало: %+v", st)
			}
			name, _ := m.naming.Asset("0.7.0", tt.format)
			st := m.Check(ctx)
			if st.State != StateAvailable || st.Latest != "0.7.0" || st.Package != name || st.Size != int64(len(body)) ||
				st.Install != tt.install || st.NotesURL != "https://github.com/"+fakeRepo+"/releases/tag/v0.7.0" {
				t.Fatalf("Check: %+v", st)
			}
			st = m.Download(ctx)
			if st.State != StateReady || st.Received != int64(len(body)) || st.Error != nil {
				t.Fatalf("Download: %+v", st)
			}
			file := filepath.Join(dir, "0.7.0", name)
			if got, err := os.ReadFile(file); err != nil || string(got) != string(body) {
				t.Fatalf("файл пакета: %q %v", got, err)
			}
			if tt.command != "" && st.Command != tt.command+shellQuote(file) {
				t.Errorf("команда: %q", st.Command)
			}
			if tt.command == "" && st.Command != "" {
				t.Errorf("команда не нужна: %q", st.Command)
			}
			// D-046: путь к файлу уходит во фронтенд только в составе команды.
			st.Command = ""
			if b, _ := json.Marshal(st); strings.Contains(string(b), dir) || strings.Contains(string(b), "releases/download") {
				t.Errorf("в статусе путь или адрес пакета: %s", b)
			}
			how, err := m.Install(ctx)
			if err != nil || how != tt.install {
				t.Fatalf("Install: %v %v", how, err)
			}
			if calls := op.list(); !slices.Equal(calls, []string{tt.call}) {
				t.Errorf("действие системы: %v", calls)
			}
			noParts(t, dir)

			mu.Lock()
			defer mu.Unlock()
			var states []State
			for i, s := range seen {
				if i > 0 && s.Revision <= seen[i-1].Revision {
					t.Errorf("Revision не растёт: %d после %d", s.Revision, seen[i-1].Revision)
				}
				if len(states) == 0 || states[len(states)-1] != s.State {
					states = append(states, s.State)
				}
			}
			want := []State{StateChecking, StateAvailable, StateDownloading, StateReady}
			if !slices.Equal(states, want) {
				t.Errorf("состояния: %v, ждали %v", states, want)
			}
		})
	}
}

func TestCheckOutcomes(t *testing.T) {
	deb := "demo_0.7.0_amd64.deb"
	for _, tt := range []struct {
		name    string
		current string
		change  func(g *fakeGitHub)
		state   State
		code    string
	}{
		{"версия актуальна", "0.7.0", nil, StateCurrent, ""},
		{"своя версия новее", "0.8.0", nil, StateCurrent, ""},
		{"сборка после тега", "0.7.0-3-gabc123", nil, StateCurrent, ""},
		{"сборка разработки", "0.7.0-dev", nil, StateAvailable, ""},
		{"прежний выпуск без пакета формата", "0.8.0", func(g *fakeGitHub) {
			g.assets = slices.DeleteFunc(g.assets, func(a fakeAsset) bool { return a.Name == deb })
		}, StateCurrent, ""},
		{"выпуска нет", "0.6.0", func(g *fakeGitHub) { g.status = 404 }, StateFailed, "update.no-release"},
		{"лимит API", "0.6.0", func(g *fakeGitHub) { g.status = 429 }, StateFailed, "update.rate-limited"},
		{"нет пакета формата", "0.6.0", func(g *fakeGitHub) {
			g.assets = slices.DeleteFunc(g.assets, func(a fakeAsset) bool { return a.Name == deb })
		}, StateFailed, "update.no-package"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			g := newFakeGitHub(t, "v0.7.0", releaseFiles(FormatDeb, "0.7.0", []byte("пакет")))
			if tt.change != nil {
				g.set(tt.change)
			}
			m, _, _ := newManager(t, g, FormatDeb, tt.current, nil)
			st := m.Check(context.Background())
			if st.State != tt.state || errCode(st) != tt.code {
				t.Fatalf("Check: %+v", st)
			}
			if tt.state == StateCurrent && (st.Latest != "0.7.0" || st.Package != "") {
				t.Errorf("актуальная версия: %+v", st)
			}
			if tt.code != "" {
				if d := m.Download(context.Background()); d.State != StateFailed || g.requests.Load() != 1 {
					t.Errorf("скачивание после отказа: %+v, запросов %d", d, g.requests.Load())
				}
			}
		})
	}
}

func TestDownloadRejects(t *testing.T) {
	const deb = "demo_0.7.0_amd64.deb"
	const sums = "SHA256SUMS-linux.txt"
	other := sha([]byte("другое"))
	byName := func(name string, f func(a *fakeAsset)) func(g *fakeGitHub) {
		return func(g *fakeGitHub) {
			for i := range g.assets {
				if g.assets[i].Name == name {
					f(&g.assets[i])
				}
			}
		}
	}
	for _, tt := range []struct {
		name   string
		change func(g *fakeGitHub)
		code   string
		reason string
	}{
		{"сумма в файле сумм не та", byName(sums, func(a *fakeAsset) {
			a.body, a.Digest = []byte(other+"  "+deb+"\n"), ""
		}), "update.mismatch", "digest"},
		{"сумма не та и digest нет", func(g *fakeGitHub) {
			byName(sums, func(a *fakeAsset) { a.body = []byte(other + "  " + deb + "\n") })(g)
			byName(deb, func(a *fakeAsset) { a.Digest = "-" })(g)
		}, "update.mismatch", "sum"},
		{"digest расходится с файлом сумм", byName(deb, func(a *fakeAsset) { a.Digest = "sha256:" + other }), "update.mismatch", "digest"},
		{"нет файла сумм", func(g *fakeGitHub) {
			g.assets = slices.DeleteFunc(g.assets, func(a fakeAsset) bool { return a.Name == sums })
		}, "update.no-sums", "missing"},
		{"пакета нет в файле сумм", byName(sums, func(a *fakeAsset) { a.body = []byte(other + "  other.deb\n") }), "update.no-sums", "entry"},
		{"файл сумм больше 64 КиБ", byName(sums, func(a *fakeAsset) { a.body = []byte(strings.Repeat(" ", maxSumsBody+1)) }), "update.size", "too-large"},
		{"файл короче заявленного", byName(deb, func(a *fakeAsset) { a.Size = 100 }), "update.size", "short"},
		{"файл больше заявленного", byName(deb, func(a *fakeAsset) { a.Size = 2 }), "update.size", "too-large"},
		{"перенаправление на чужой хост", func(g *fakeGitHub) {
			g.redirect["/"+fakeRepo+"/releases/download/v0.7.0/"+deb] = "https://example.com/x.deb"
		}, "update.host", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			g := newFakeGitHub(t, "v0.7.0", releaseFiles(FormatDeb, "0.7.0", []byte("пакет")))
			g.set(tt.change)
			m, op, dir := newManager(t, g, FormatDeb, "0.6.0", nil)
			if st := m.Check(ctx); st.State != StateAvailable {
				t.Fatalf("Check: %+v", st)
			}
			st := m.Download(ctx)
			if st.State != StateFailed || errCode(st) != tt.code || st.Error.Params["reason"] != tt.reason {
				t.Fatalf("Download: %+v %+v", st, st.Error)
			}
			if st.Received != 0 || st.Command != "" || st.Package != deb {
				t.Errorf("статус после отказа: %+v", st)
			}
			noParts(t, dir)
			if _, err := os.Stat(filepath.Join(dir, "0.7.0", deb)); !os.IsNotExist(err) {
				t.Errorf("отвергнутый пакет остался: %v", err)
			}
			if _, err := m.Install(ctx); errorCode(err) != "update.not-ready" || len(op.list()) != 0 {
				t.Errorf("Install после отказа: %v %v", err, op.list())
			}
		})
	}
}

// errorCode — код *apperr.Error или пусто.
func errorCode(err error) string {
	f := failure(err, "")
	return f.Code
}

func TestInstallRechecks(t *testing.T) {
	const deb = "demo_0.7.0_amd64.deb"
	for _, tt := range []struct {
		name   string
		change func(file string) error
	}{
		{"подмена того же размера", func(f string) error { return os.WriteFile(f, []byte("ПАКЕТ"), 0o600) }},
		{"подмена другого размера", func(f string) error { return os.WriteFile(f, []byte("подмена"), 0o600) }},
		{"файл удалён", os.Remove},
		{"на месте файла каталог", func(f string) error {
			if err := os.Remove(f); err != nil {
				return err
			}
			return os.Mkdir(f, 0o700)
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			g := newFakeGitHub(t, "v0.7.0", releaseFiles(FormatDeb, "0.7.0", []byte("пакет")))
			m, op, dir := newManager(t, g, FormatDeb, "0.6.0", nil)
			m.Check(ctx)
			if st := m.Download(ctx); st.State != StateReady {
				t.Fatalf("Download: %+v", st)
			}
			if err := tt.change(filepath.Join(dir, "0.7.0", deb)); err != nil {
				t.Fatal(err)
			}
			if _, err := m.Install(ctx); errorCode(err) != "update.mismatch" || len(op.list()) != 0 {
				t.Fatalf("Install: %v %v", err, op.list())
			}
			st := m.Status()
			if st.State != StateAvailable || st.Command != "" || errCode(st) != "update.mismatch" {
				t.Errorf("после отказа пакет нужно скачать заново: %+v", st)
			}
			if _, err := m.Install(ctx); errorCode(err) != "update.not-ready" {
				t.Errorf("повторная установка: %v", err)
			}
			if st := m.Download(ctx); st.State != StateReady {
				t.Errorf("повторное скачивание: %+v", st)
			}
		})
	}
}

func TestInstallFailures(t *testing.T) {
	ctx := context.Background()
	g := newFakeGitHub(t, "v0.7.0", releaseFiles(FormatNSIS, "0.7.0", []byte("установщик")))
	m, op, _ := newManager(t, g, FormatNSIS, "0.6.0", nil)
	if _, err := m.Install(ctx); errorCode(err) != "update.not-ready" {
		t.Errorf("до скачивания: %v", err)
	}
	m.Check(ctx)
	m.Download(ctx)

	op.err = errors.New("нет прав")
	if _, err := m.Install(ctx); errorCode(err) != "update.launch" {
		t.Errorf("отказ системы: %v", err)
	}
	if st := m.Status(); st.State != StateReady {
		t.Errorf("после отказа запуска пакет остаётся готовым: %+v", st)
	}

	canceled, cancel := context.WithCancel(ctx)
	cancel()
	op.err = nil
	if _, err := m.Install(canceled); errorCode(err) != "update.canceled" {
		t.Errorf("прерванная сверка: %v", err)
	}
	if st := m.Status(); st.State != StateReady {
		t.Errorf("прерванная сверка не должна терять пакет: %+v", st)
	}
	if how, err := m.Install(ctx); err != nil || how != InstallRun {
		t.Errorf("установка: %v %v", how, err)
	}
	if calls := op.list(); len(calls) != 2 {
		t.Errorf("вызовы: %v", calls)
	}
}

// Сборка без формата и без пакета формата в сеть не ходит.
func TestUnsupportedBuildStaysOffline(t *testing.T) {
	for _, tt := range []struct {
		name   string
		app    string
		format Format
	}{
		{"без формата", "demo", FormatNone},
		{"неизвестный формат", "demo", Format("snap")},
		{"без имени приложения", "", FormatDeb},
	} {
		t.Run(tt.name, func(t *testing.T) {
			g := newFakeGitHub(t, "v0.7.0", releaseFiles(FormatDeb, "0.7.0", []byte("пакет")))
			m := New(Options{App: tt.app, Repo: fakeRepo, Current: "0.0.1", Format: tt.format, Dir: t.TempDir(), Client: g.client(), Opener: &fakeOpener{}, Log: slog.New(slog.DiscardHandler)})
			defer m.Close()
			ctx := context.Background()
			for _, st := range []Status{m.Status(), m.Check(ctx), m.Download(ctx)} {
				if st.State != StateUnsupported || st.Format != FormatNone {
					t.Errorf("статус: %+v", st)
				}
			}
			if _, err := m.Install(ctx); errorCode(err) != "update.not-ready" {
				t.Errorf("Install: %v", err)
			}
			if n := g.requests.Load(); n != 0 {
				t.Errorf("запросов к GitHub: %d", n)
			}
		})
	}
}

// Новая загрузка убирает пакеты прежних версий и обрывки этой, но не чужие файлы.
func TestDownloadPrunesOldVersions(t *testing.T) {
	ctx := context.Background()
	g := newFakeGitHub(t, "v0.7.0", releaseFiles(FormatDeb, "0.7.0", []byte("пакет")))
	m, _, dir := newManager(t, g, FormatDeb, "0.6.0", nil)
	write := func(rel, body string) string {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	old := write("0.6.5/demo_0.6.5_amd64.deb", "старый")
	stale := write("0.7.0/demo_0.7.0_amd64.deb.123.part", "обрывок")
	foreign := []string{write("notes.txt", "чужой"), write("cache/file", "чужой"), write("0.7.0/readme", "рядом")}
	m.Check(ctx)
	if st := m.Download(ctx); st.State != StateReady {
		t.Fatalf("Download: %+v", st)
	}
	for _, p := range []string{filepath.Dir(old), stale} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s остался: %v", p, err)
		}
	}
	for _, p := range foreign {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("чужой файл удалён: %v", err)
		}
	}
}

// waitState ждёт состояния s.
func waitState(t *testing.T, m *Manager, s State) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for m.Status().State != s {
		if time.Now().After(deadline) {
			t.Fatalf("нет состояния %s: %+v", s, m.Status())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// Отмена прерывает скачивание, повторные вызовы во время скачивания ничего
// не запускают, повторная попытка проходит.
func TestCancelAndRetry(t *testing.T) {
	ctx := context.Background()
	g := newFakeGitHub(t, "v0.7.0", releaseFiles(FormatDeb, "0.7.0", []byte("пакет целиком")))
	hold := make(chan struct{})
	g.set(func(g *fakeGitHub) { g.hold = hold })
	m, _, dir := newManager(t, g, FormatDeb, "0.6.0", nil)
	m.Check(ctx)

	done := make(chan Status)
	go func() { done <- m.Download(ctx) }()
	waitState(t, m, StateDownloading)
	for g.inflight.Load() == 0 {
		time.Sleep(5 * time.Millisecond)
	}
	before := g.requests.Load()
	if st := m.Download(ctx); st.State != StateDownloading {
		t.Errorf("второе скачивание: %s", st.State)
	}
	if st := m.Check(ctx); st.State != StateDownloading {
		t.Errorf("проверка во время скачивания: %s", st.State)
	}
	if _, err := m.Install(ctx); errorCode(err) != "update.not-ready" {
		t.Errorf("установка во время скачивания: %v", err)
	}
	if g.requests.Load() != before {
		t.Errorf("повторные вызовы ходили в сеть")
	}
	m.Cancel()
	st := <-done
	if st.State != StateFailed || errCode(st) != "update.canceled" {
		t.Fatalf("после отмены: %+v", st)
	}
	noParts(t, dir)

	close(hold)
	g.set(func(g *fakeGitHub) { g.hold = nil })
	if st := m.Download(ctx); st.State != StateReady {
		t.Errorf("повторная попытка: %+v", st)
	}
}

// Неудачная повторная проверка не оставляет в статусе пакет прошлой.
func TestFailedRecheckForgetsPackage(t *testing.T) {
	ctx := context.Background()
	g := newFakeGitHub(t, "v0.7.0", releaseFiles(FormatDeb, "0.7.0", []byte("пакет")))
	m, _, _ := newManager(t, g, FormatDeb, "0.6.0", nil)
	m.Check(ctx)
	if st := m.Download(ctx); st.State != StateReady {
		t.Fatalf("Download: %+v", st)
	}
	g.set(func(g *fakeGitHub) { g.status = 502 })
	st := m.Check(ctx)
	if st.State != StateFailed || st.Package != "" || st.Latest != "" || st.Command != "" {
		t.Errorf("после неудачной проверки: %+v", st)
	}
	n := g.requests.Load()
	if st := m.Download(ctx); st.State != StateFailed || g.requests.Load() != n {
		t.Errorf("скачивание без выпуска: %+v", st)
	}
	if _, err := m.Install(ctx); errorCode(err) != "update.not-ready" {
		t.Errorf("установка без выпуска: %v", err)
	}
}

// Параллельные вызовы из многих горутин: одна операция за раз, без гонок.
func TestConcurrentCalls(t *testing.T) {
	ctx := context.Background()
	g := newFakeGitHub(t, "v0.7.0", releaseFiles(FormatDeb, "0.7.0", []byte("пакет")))
	hold := make(chan struct{})
	g.set(func(g *fakeGitHub) { g.hold = hold })
	m, _, _ := newManager(t, g, FormatDeb, "0.6.0", func(Status) {})
	m.Check(ctx)
	go m.Download(ctx)
	for g.inflight.Load() == 0 {
		time.Sleep(5 * time.Millisecond)
	}
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			m.Download(ctx)
			m.Check(ctx)
			_, _ = m.Install(ctx)
			_ = m.Status()
		})
	}
	wg.Wait()
	if p := g.peak.Load(); p != 1 {
		t.Errorf("одновременных скачиваний %d", p)
	}
	close(hold)
	g.set(func(g *fakeGitHub) { g.hold = nil })
	waitState(t, m, StateFailed) // сервер отдал только первый байт файла сумм

	var calls sync.WaitGroup
	for range 10 {
		calls.Go(func() { m.Download(ctx); m.Cancel(); _ = m.Status() })
	}
	calls.Wait()
	if st := m.Status(); st.State == StateDownloading || st.State == StateChecking {
		t.Errorf("операция не завершилась: %+v", st)
	}
}

// Close прерывает скачивание и дожидается его конца; потом операции не идут.
func TestCloseWaits(t *testing.T) {
	ctx := context.Background()
	g := newFakeGitHub(t, "v0.7.0", releaseFiles(FormatDeb, "0.7.0", []byte("пакет целиком")))
	hold := make(chan struct{})
	defer close(hold)
	g.set(func(g *fakeGitHub) { g.hold = hold })
	m, _, dir := newManager(t, g, FormatDeb, "0.6.0", nil)
	m.Check(ctx)
	done := make(chan struct{})
	go func() { m.Download(ctx); close(done) }()
	for g.inflight.Load() == 0 {
		time.Sleep(5 * time.Millisecond)
	}
	m.Close()
	select {
	case <-done:
	default:
		t.Fatal("Close вернулся раньше скачивания")
	}
	noParts(t, dir)
	n := g.requests.Load()
	if st := m.Check(ctx); st.State != StateFailed || g.requests.Load() != n {
		t.Fatalf("Check после Close: %+v", st) // дальше скачивание повисло бы на hold
	}
	if st := m.Download(ctx); st.State != StateFailed || g.requests.Load() != n {
		t.Errorf("Download после Close: %+v", st)
	}
	m.Close() // повторный Close не блокирует
}

func TestShellQuote(t *testing.T) {
	for _, tt := range []struct{ in, want string }{
		{"/home/u/.local/share/demo/updates/0.7.0/demo_0.7.0_amd64.deb", "/home/u/.local/share/demo/updates/0.7.0/demo_0.7.0_amd64.deb"},
		{"/home/u/Мои файлы/x.deb", "'/home/u/Мои файлы/x.deb'"},
		{"/home/o'brien/x.deb", `'/home/o'\''brien/x.deb'`},
		{"", "''"},
	} {
		if got := shellQuote(tt.in); got != tt.want {
			t.Errorf("shellQuote(%q) = %q, ждали %q", tt.in, got, tt.want)
		}
	}
}

// Обрыв соединения при заявленном Content-Length: сетевая ошибка, без
// обрывков, повтор проходит.
func TestDownloadInterruptedAndRetry(t *testing.T) {
	ctx := context.Background()
	body := []byte(strings.Repeat("x", 128<<10))
	g := newFakeGitHub(t, "v0.7.0", releaseFiles(FormatDeb, "0.7.0", body))
	m, _, dir := newManager(t, g, FormatDeb, "0.6.0", nil)
	m.Check(ctx)
	g.set(func(g *fakeGitHub) { g.cut = 1024 })
	if st := m.Download(ctx); st.State != StateFailed || errCode(st) != "update.network" {
		t.Fatalf("обрыв: %+v %+v", st, st.Error)
	}
	noParts(t, dir)
	g.set(func(g *fakeGitHub) { g.cut = 0 })
	if st := m.Download(ctx); st.State != StateReady {
		t.Errorf("повтор: %+v", st)
	}
}

// Каталог загрузок недоступен для записи: update.write, без обрывков, после
// исправления повтор проходит.
func TestDownloadDirFailures(t *testing.T) {
	for _, tt := range []struct {
		name  string
		spoil func(t *testing.T, dir string)
		fix   func(t *testing.T, dir string)
	}{
		{"на месте каталога файл", func(t *testing.T, dir string) {
			if err := os.WriteFile(dir, []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, func(t *testing.T, dir string) {
			if err := os.Remove(dir); err != nil {
				t.Fatal(err)
			}
		}},
		{"каталог только для чтения", func(t *testing.T, dir string) {
			if os.Geteuid() == 0 || runtime.GOOS == "windows" {
				t.Skip("права Unix здесь не действуют")
			}
			if err := os.Mkdir(dir, 0o500); err != nil {
				t.Fatal(err)
			}
		}, func(t *testing.T, dir string) {
			if err := os.Chmod(dir, 0o700); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			g := newFakeGitHub(t, "v0.7.0", releaseFiles(FormatDeb, "0.7.0", []byte("пакет")))
			m, _, dir := newManager(t, g, FormatDeb, "0.6.0", nil)
			m.Check(ctx)
			tt.spoil(t, dir)
			t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
			if st := m.Download(ctx); st.State != StateFailed || errCode(st) != "update.write" {
				t.Fatalf("Download: %+v %+v", st, st.Error)
			}
			tt.fix(t, dir)
			noParts(t, dir)
			if st := m.Download(ctx); st.State != StateReady {
				t.Errorf("повтор: %+v", st)
			}
		})
	}
}

// Итоговый статус уходит в OnChange, когда Manager уже свободен: получатель
// может сразу начать следующую операцию. Цепочка Check → Download → Install
// идёт целиком из OnChange, каждый статус приходит один раз и по порядку.
func TestOnChangeChainsOperations(t *testing.T) {
	ctx := context.Background()
	g := newFakeGitHub(t, "v0.7.0", releaseFiles(FormatNSIS, "0.7.0", []byte("установщик")))
	var (
		m          *Manager
		seen       []Status
		installErr = errors.New("Install не вызывался")
	)
	m, op, _ := newManager(t, g, FormatNSIS, "0.6.0", func(st Status) {
		seen = append(seen, st)
		switch st.State {
		case StateAvailable:
			if got := m.Download(ctx); got.State != StateReady {
				t.Errorf("Download из OnChange: %+v", got)
			}
		case StateReady:
			_, installErr = m.Install(ctx)
		}
	})
	m.Check(ctx)
	if installErr != nil {
		t.Fatalf("Install из OnChange: %v", installErr)
	}
	op.mu.Lock()
	got := slices.Clone(op.calls)
	op.mu.Unlock()
	if len(got) != 1 || !strings.HasPrefix(got[0], "run ") {
		t.Errorf("вызовы Opener: %v", got)
	}
	var states []State
	for i, st := range seen {
		if st.State != StateDownloading || i == 0 || seen[i-1].State != StateDownloading {
			states = append(states, st.State)
		}
		if i > 0 && st.Revision <= seen[i-1].Revision {
			t.Errorf("Revision не растёт: %d после %d", st.Revision, seen[i-1].Revision)
		}
	}
	want := []State{StateChecking, StateAvailable, StateDownloading, StateReady}
	if !slices.Equal(states, want) {
		t.Errorf("статусы: %v, want %v", states, want)
	}
}
