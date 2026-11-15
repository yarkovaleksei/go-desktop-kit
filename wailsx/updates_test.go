package wailsx

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yarkovaleksei/go-desktop-kit/apperr"
	"github.com/yarkovaleksei/go-desktop-kit/updater"
)

const (
	testRepo    = "owner/demo"
	testApp     = "demo"
	testCurrent = "0.6.0"
	testLatest  = "0.7.0"
	// waitLimit — сколько ждать события в тестах.
	waitLimit = 10 * time.Second
)

// fakeGitHub — подставной GitHub на уровне транспорта: API последнего
// выпуска и скачивание вложений, без сети.
type fakeGitHub struct {
	mu    sync.Mutex
	files map[string][]byte
	// hold, если задан, держит тело вложения после первого байта, пока его не
	// закроют или не отменят запрос.
	hold      chan struct{}
	deadlines map[string]time.Duration // "api" и "asset" → остаток срока запроса
	assetGets int
}

func newFakeGitHub(f updater.Format, body []byte) *fakeGitHub {
	n := updater.Naming{App: testApp}
	name, _ := n.Asset(testLatest, f)
	sum := sha256.Sum256(body)
	return &fakeGitHub{
		files: map[string][]byte{
			name:      body,
			n.Sums(f): []byte(hex.EncodeToString(sum[:]) + "  " + name + "\n"),
		},
		deadlines: map[string]time.Duration{},
	}
}

func (g *fakeGitHub) RoundTrip(r *http.Request) (*http.Response, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	kind := "asset"
	if r.URL.Host == "api.github.com" {
		kind = "api"
	}
	if dl, ok := r.Context().Deadline(); ok {
		g.deadlines[kind] = time.Until(dl)
	}
	resp := func(code int, body io.ReadCloser, size int) *http.Response {
		return &http.Response{StatusCode: code, Body: body, ContentLength: int64(size), Request: r,
			Header: http.Header{"Content-Length": {strconv.Itoa(size)}}}
	}
	if kind == "api" {
		if r.URL.Path != "/repos/"+testRepo+"/releases/latest" {
			return resp(http.StatusNotFound, http.NoBody, 0), nil
		}
		b := g.release()
		return resp(http.StatusOK, io.NopCloser(bytes.NewReader(b)), len(b)), nil
	}
	name := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
	body, ok := g.files[name]
	if !ok {
		return resp(http.StatusNotFound, http.NoBody, 0), nil
	}
	g.assetGets++
	if g.hold != nil {
		return resp(http.StatusOK, &heldBody{ctx: r.Context(), hold: g.hold, data: body}, len(body)), nil
	}
	return resp(http.StatusOK, io.NopCloser(bytes.NewReader(body)), len(body)), nil
}

func (g *fakeGitHub) release() []byte {
	type asset struct {
		Name   string `json:"name"`
		URL    string `json:"browser_download_url"`
		Size   int    `json:"size"`
		Digest string `json:"digest"`
		State  string `json:"state"`
	}
	var assets []asset
	for name, body := range g.files {
		sum := sha256.Sum256(body)
		assets = append(assets, asset{
			Name: name, Size: len(body), State: "uploaded",
			URL:    "https://github.com/" + testRepo + "/releases/download/v" + testLatest + "/" + name,
			Digest: "sha256:" + hex.EncodeToString(sum[:]),
		})
	}
	b, _ := json.Marshal(map[string]any{"tag_name": "v" + testLatest, "assets": assets})
	return b
}

func (g *fakeGitHub) set(f func(*fakeGitHub)) {
	g.mu.Lock()
	defer g.mu.Unlock()
	f(g)
}

func (g *fakeGitHub) deadline(kind string) (time.Duration, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	d, ok := g.deadlines[kind]
	return d, ok
}

func (g *fakeGitHub) gets() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.assetGets
}

// heldBody отдаёт первый байт и ждёт, пока закроют hold или отменят запрос.
type heldBody struct {
	ctx  context.Context
	hold chan struct{}
	data []byte
	sent int
}

func (b *heldBody) Read(p []byte) (int, error) {
	if b.sent == 0 && len(b.data) > 0 {
		p[0] = b.data[0]
		b.sent = 1
		return 1, nil
	}
	select {
	case <-b.hold:
	case <-b.ctx.Done():
		return 0, b.ctx.Err()
	}
	if b.sent >= len(b.data) {
		return 0, io.EOF
	}
	n := copy(p, b.data[b.sent:])
	b.sent += n
	return n, nil
}

func (b *heldBody) Close() error { return nil }

// fakeOpener записывает вызовы вместо действий системы.
type fakeOpener struct {
	mu    sync.Mutex
	calls []string
}

func (o *fakeOpener) record(what, path string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.calls = append(o.calls, what+" "+filepath.Base(path))
	return nil
}

func (o *fakeOpener) Reveal(_ context.Context, p string) error { return o.record("reveal", p) }
func (o *fakeOpener) Open(_ context.Context, p string) error   { return o.record("open", p) }
func (o *fakeOpener) Run(_ context.Context, p string) error    { return o.record("run", p) }

func (o *fakeOpener) got() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]string(nil), o.calls...)
}

// harness — сервис на подставных GitHub и Opener; статусы из OnChange
// приходят в канал, выход приложения — в канал quits.
type harness struct {
	s       *UpdatesService
	gh      *fakeGitHub
	op      *fakeOpener
	changes chan updater.Status
	quits   chan time.Time
}

func newHarness(t *testing.T, f updater.Format) *harness {
	t.Helper()
	h := &harness{
		gh:      newFakeGitHub(f, bytes.Repeat([]byte("пакет"), 1000)),
		op:      &fakeOpener{},
		changes: make(chan updater.Status, 1000),
		quits:   make(chan time.Time, 10),
	}
	h.s = NewUpdatesService(updater.Options{
		App:      testApp,
		Repo:     testRepo,
		Current:  testCurrent,
		Format:   f,
		Dir:      filepath.Join(t.TempDir(), "updates"),
		Client:   &updater.Client{HTTP: &http.Client{Transport: h.gh}},
		Opener:   h.op,
		OnChange: func(st updater.Status) { h.changes <- st },
		Log:      slog.New(slog.DiscardHandler),
	})
	h.s.quit = func() { h.quits <- time.Now() }
	t.Cleanup(func() { _ = h.s.ServiceShutdown() })
	return h
}

// waitState ждёт статус state из OnChange и возвращает его.
func (h *harness) waitState(t *testing.T, state updater.State) updater.Status {
	t.Helper()
	timeout := time.After(waitLimit)
	for {
		select {
		case st := <-h.changes:
			if st.State == state {
				return st
			}
		case <-timeout:
			t.Fatalf("не дождались состояния %s; сейчас %+v", state, h.s.Status())
		}
	}
}

// drain забирает накопленные статусы.
func (h *harness) drain() []updater.State {
	var states []updater.State
	for {
		select {
		case st := <-h.changes:
			states = append(states, st.State)
		default:
			return states
		}
	}
}

func errCode(err error) string {
	var ae *apperr.Error
	if errors.As(err, &ae) {
		return ae.Code
	}
	return ""
}

// Полный путь установщика: статусы приходят через OnChange по порядку,
// Download не блокирует, Install для формата run запускает установщик и
// закрывает приложение после паузы.
func TestUpdatesServiceRun(t *testing.T) {
	h := newHarness(t, updater.FormatNSIS)
	st := h.s.Check(context.Background())
	if st.State != updater.StateAvailable || st.Latest != testLatest {
		t.Fatalf("Check: %+v", st)
	}
	if got := h.drain(); len(got) != 2 || got[0] != updater.StateChecking || got[1] != updater.StateAvailable {
		t.Errorf("статусы проверки: %v", got)
	}

	h.gh.set(func(g *fakeGitHub) { g.hold = make(chan struct{}) })
	start := time.Now()
	h.s.Download()
	if d := time.Since(start); d > time.Second {
		t.Errorf("Download блокировал %v", d)
	}
	h.waitState(t, updater.StateDownloading)
	h.gh.set(func(g *fakeGitHub) { close(g.hold) })
	ready := h.waitState(t, updater.StateReady)
	if ready.Install != updater.InstallRun {
		t.Errorf("Install в статусе: %q", ready.Install)
	}
	if s := h.s.Status(); s.Revision != ready.Revision {
		t.Errorf("Status() отстаёт от события: %d, событие %d", s.Revision, ready.Revision)
	}

	start = time.Now()
	if err := h.s.Install(context.Background()); err != nil {
		t.Fatalf("Install: %v", err)
	}
	if got := h.op.got(); len(got) != 1 || !strings.HasPrefix(got[0], "run ") {
		t.Errorf("вызовы Opener: %v", got)
	}
	select {
	case at := <-h.quits:
		// Пауза нужна, чтобы ответ Install дошёл до фронтенда.
		if d := at.Sub(start); d < 250*time.Millisecond {
			t.Errorf("приложение закрыто через %v, пауза меньше 300 мс", d)
		}
	case <-time.After(waitLimit):
		t.Fatal("после запуска установщика приложение не закрылось")
	}
}

// Пакет Linux ставит пользователь командой: приложение не закрывается.
func TestUpdatesServiceCommandKeepsApp(t *testing.T) {
	h := newHarness(t, updater.FormatDeb)
	h.s.Check(context.Background())
	h.s.Download()
	if st := h.waitState(t, updater.StateReady); !strings.HasPrefix(st.Command, "sudo apt install ") {
		t.Errorf("команда: %q", st.Command)
	}
	if err := h.s.Install(context.Background()); err != nil {
		t.Fatalf("Install: %v", err)
	}
	if got := h.op.got(); len(got) != 1 || !strings.HasPrefix(got[0], "reveal ") {
		t.Errorf("вызовы Opener: %v", got)
	}
	select {
	case <-h.quits:
		t.Error("приложение закрыто после пакета, который ставит пользователь")
	case <-time.After(3 * quitDelay):
	}
}

// Cancel прерывает фоновое скачивание; повтор после отмены разрешён.
func TestUpdatesServiceCancel(t *testing.T) {
	h := newHarness(t, updater.FormatNSIS)
	h.s.Check(context.Background())
	h.gh.set(func(g *fakeGitHub) { g.hold = make(chan struct{}) })
	h.s.Download()
	h.waitState(t, updater.StateDownloading)
	h.s.Cancel()
	st := h.waitState(t, updater.StateFailed)
	if st.Error == nil || st.Error.Code != "update.canceled" {
		t.Errorf("после Cancel: %+v", st)
	}

	h.gh.set(func(g *fakeGitHub) { g.hold = nil })
	h.s.Download()
	h.waitState(t, updater.StateReady)
}

// ServiceShutdown прерывает скачивание и дожидается его; после него
// скачивание не начинается.
func TestUpdatesServiceShutdown(t *testing.T) {
	h := newHarness(t, updater.FormatNSIS)
	h.s.Check(context.Background())
	h.gh.set(func(g *fakeGitHub) { g.hold = make(chan struct{}) })
	h.s.Download()
	h.waitState(t, updater.StateDownloading)

	done := make(chan struct{})
	go func() {
		_ = h.s.ServiceShutdown()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(waitLimit):
		t.Fatal("ServiceShutdown не вернулся")
	}
	if st := h.s.Status(); st.State == updater.StateDownloading {
		t.Errorf("после ServiceShutdown скачивание идёт: %+v", st)
	}

	gets := h.gh.gets()
	h.s.Download()
	time.Sleep(100 * time.Millisecond)
	if h.gh.gets() != gets {
		t.Error("Download после ServiceShutdown пошёл в сеть")
	}
}

// Проверка ограничена 20 с, фоновое скачивание — 30 мин и не зависит от
// срока вызова Download.
func TestUpdatesServiceTimeouts(t *testing.T) {
	h := newHarness(t, updater.FormatNSIS)
	h.s.Check(context.Background())
	if d, ok := h.gh.deadline("api"); !ok || d > checkTimeout || d < checkTimeout-5*time.Second {
		t.Errorf("срок проверки: %v (задан %v)", d, ok)
	}
	h.s.Download()
	h.waitState(t, updater.StateReady)
	if d, ok := h.gh.deadline("asset"); !ok || d > downloadTimeout || d < downloadTimeout-time.Minute {
		t.Errorf("срок скачивания: %v (задан %v)", d, ok)
	}
	if checkTimeout != 20*time.Second || downloadTimeout != 30*time.Minute {
		t.Errorf("сроки: проверка %v, скачивание %v", checkTimeout, downloadTimeout)
	}
}

// Сборка без формата: статус unsupported, установка отказывает кодом.
func TestUpdatesServiceUnsupported(t *testing.T) {
	h := newHarness(t, updater.FormatNone)
	if st := h.s.Check(context.Background()); st.State != updater.StateUnsupported || st.Current != testCurrent {
		t.Errorf("Check: %+v", st)
	}
	if err := h.s.Install(context.Background()); errCode(err) != "update.not-ready" {
		t.Errorf("Install: %v", err)
	}
	if got := h.op.got(); len(got) != 0 {
		t.Errorf("вызовы Opener: %v", got)
	}
}

// Прерванная сверка перед установкой даёт код update.canceled, а не
// update.unknown, и приложение не закрывается.
func TestUpdatesServiceInstallCanceled(t *testing.T) {
	h := newHarness(t, updater.FormatNSIS)
	h.s.Check(context.Background())
	h.s.Download()
	h.waitState(t, updater.StateReady)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := h.s.Install(ctx)
	if code := errCode(err); code != "update.canceled" {
		t.Errorf("Install с отменённым контекстом: %v (код %q)", err, code)
	}
	select {
	case <-h.quits:
		t.Error("приложение закрыто после прерванной установки")
	case <-time.After(3 * quitDelay):
	}
}

// Приложение выходит после установщика и замены AppImage, но не после
// способов, где пакет ставит пользователь или система.
func TestQuitAfter(t *testing.T) {
	for how, want := range map[updater.Install]bool{
		updater.InstallRun:     true,
		updater.InstallReplace: true,
		updater.InstallCommand: false,
		updater.InstallOpen:    false,
		updater.InstallReveal:  false,
		"":                     false,
	} {
		if got := quitAfter(how); got != want {
			t.Errorf("quitAfter(%q) = %v, want %v", how, got, want)
		}
	}
}

// Пустой Opener заменяется системным, заданный остаётся; OnChange
// вызывающего сохраняется и без него не нужен.
func TestWithDefaults(t *testing.T) {
	if _, ok := withDefaults(updater.Options{}).Opener.(systemOpener); !ok {
		t.Error("пустой Opener не заменён на Opener()")
	}
	op := &fakeOpener{}
	var got []updater.State
	o := withDefaults(updater.Options{Opener: op, OnChange: func(st updater.Status) { got = append(got, st.State) }})
	if o.Opener != op {
		t.Error("заданный Opener заменён")
	}
	o.OnChange(updater.Status{State: updater.StateReady})
	if len(got) != 1 || got[0] != updater.StateReady {
		t.Errorf("OnChange вызывающего: %v", got)
	}
	withDefaults(updater.Options{}).OnChange(updater.Status{})
}

// Без запущенного приложения Emit ничего не делает.
func TestEmitWithoutApp(t *testing.T) {
	Emit(EventUpdateStatus, updater.Status{})
	quitApp()
}
