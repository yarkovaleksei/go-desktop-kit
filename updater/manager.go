package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/yarkovaleksei/go-desktop-kit/apperr"
)

// State — где сейчас обновление.
type State string

const (
	StateIdle        State = "idle"        // ещё не проверяли
	StateUnsupported State = "unsupported" // сборка без формата: обновляется вручную
	StateChecking    State = "checking"
	StateCurrent     State = "current" // новее выпуска нет
	StateAvailable   State = "available"
	StateDownloading State = "downloading"
	StateReady       State = "ready" // пакет скачан и сверен
	StateFailed      State = "failed"
)

// Failure — ошибка в статусе: код и параметры для словаря фронтенда.
type Failure struct {
	Code   string            `json:"code"`
	Params map[string]string `json:"params,omitempty"`
}

// Status — состояние обновления для интерфейса. Путей к файлам и адресов
// пакета в нём нет; исключение — Command, готовая команда установки с путём
// к пакету (D-046).
type Status struct {
	Revision uint64   `json:"revision"` // растёт на каждое изменение: фронтенд отбрасывает устаревшие снимки
	State    State    `json:"state"`
	Current  string   `json:"current"`
	Format   Format   `json:"format"`
	Latest   string   `json:"latest,omitempty"`
	NotesURL string   `json:"notesUrl,omitempty"`
	Package  string   `json:"package,omitempty"` // имя файла пакета
	Size     int64    `json:"size,omitempty"`
	Received int64    `json:"received,omitempty"`
	Install  Install  `json:"install,omitempty"`
	Command  string   `json:"command,omitempty"` // только для InstallCommand и только в ready
	Error    *Failure `json:"error,omitempty"`
}

// Opener — действия системы с готовым пакетом. В приложении его даёт
// wailsx, в тестах — подставной.
type Opener interface {
	Reveal(ctx context.Context, path string) error // показать файл в папке
	Open(ctx context.Context, path string) error   // открыть программой по умолчанию
	Run(ctx context.Context, path string) error    // запустить, не дожидаясь завершения
}

// Options — из чего собирается Manager.
type Options struct {
	App      string // имя приложения в именах вложений (Naming.App)
	Repo     string // «владелец/репозиторий» выпусков
	Current  string // версия этой сборки
	Format   Format // Naming.DetectFormat; FormatNone — обновление недоступно
	Dir      string // каталог загрузок, целиком принадлежит Manager: <каталог данных>/updates
	AppImage string // путь заменяемого AppImage (APPIMAGE) для FormatAppImage (D-047)
	Client   *Client
	Opener   Opener
	OnChange func(Status) // при каждой смене статуса, вне замка; итоговый статус операции — когда Manager уже свободен
	Log      *slog.Logger
}

// Manager — проверка, скачивание и установка обновления. Одновременно идёт
// не больше одной операции; повторный вызов во время операции возвращает
// текущий статус. Методы синхронные: фон и сроки задаёт вызывающий.
type Manager struct {
	opt      Options
	naming   Naming
	client   *Client
	relaunch func(appImage string) error // помощник перезапуска AppImage; в тестах подменяется

	mu      sync.Mutex
	st      Status
	release Release // выпуск последней удачной проверки, если он новее
	asset   Asset   // пакет своего формата в нём
	file    string  // готовый пакет
	sum     string  // его SHA-256
	busy    bool    // идёт Check, Download или Install
	sent    uint64  // Revision последнего статуса, ушедшего в OnChange
	closed  bool
	cancel  context.CancelFunc
	wg      sync.WaitGroup
}

// New готовит Manager. Сеть он не трогает; без формата или без пакета
// формата в схеме имён состояние unsupported, и в сеть Manager не ходит.
func New(o Options) *Manager {
	if o.Log == nil {
		o.Log = slog.Default()
	}
	client := &Client{Repo: o.Repo, UserAgent: o.App}
	if o.Client != nil {
		c := *o.Client
		if c.Repo == "" {
			c.Repo = o.Repo
		}
		client = &c
	}
	m := &Manager{opt: o, naming: Naming{App: o.App}, client: client, relaunch: startRelaunch}
	m.st = Status{Revision: 1, State: StateIdle, Current: o.Current, Format: o.Format}
	if _, ok := m.naming.Asset(o.Current, o.Format); !ok {
		m.st.State, m.st.Format = StateUnsupported, FormatNone
	}
	return m
}

// Status — текущее состояние.
func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.st
}

// update меняет статус под замком и возвращает снимок; вызывающий держит mu.
func (m *Manager) update(f func(*Status)) Status {
	f(&m.st)
	m.st.Revision++
	return m.st
}

// set меняет статус и сообщает об этом вне замка. Так уходят промежуточные
// статусы операции; итоговый задаёт settle.
func (m *Manager) set(f func(*Status)) Status {
	m.mu.Lock()
	st := m.update(f)
	m.mu.Unlock()
	m.notify(st)
	return st
}

// settle задаёт итоговый статус операции, не сообщая о нём: его отправит
// end, когда Manager освободится.
func (m *Manager) settle(f func(*Status)) Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.update(f)
}

func (m *Manager) notify(st Status) {
	m.mu.Lock()
	m.sent = max(m.sent, st.Revision)
	m.mu.Unlock()
	if m.opt.OnChange != nil {
		m.opt.OnChange(st)
	}
}

// begin занимает Manager под операцию. ok=false — занято, закрыто или
// условие can не выполнено; тогда возвращается текущий статус.
func (m *Manager) begin(ctx context.Context, can func() bool) (context.Context, Status, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.busy || m.closed || !can() {
		return nil, m.st, false
	}
	m.busy = true
	m.wg.Add(1)
	ctx, m.cancel = context.WithCancel(ctx)
	return ctx, m.st, true
}

// end освобождает Manager после операции и только потом сообщает её итоговый
// статус: получатель OnChange может сразу начать следующую операцию —
// Install после ready, Download после failed.
func (m *Manager) end() {
	defer m.wg.Done()
	m.mu.Lock()
	m.cancel()
	m.busy, m.cancel = false, nil
	st, pending := m.st, m.st.Revision != m.sent
	m.mu.Unlock()
	if pending {
		m.notify(st)
	}
}

// failure — ошибка для статуса. Чужая ошибка получает код операции
// fallback без текста: текст уходит только в журнал.
func failure(err error, fallback string) *Failure {
	var ae *apperr.Error
	if errors.As(err, &ae) {
		return &Failure{Code: ae.Code, Params: ae.Params}
	}
	return &Failure{Code: fallback}
}

// failed переводит статус в failed с ошибкой err.
func (m *Manager) failed(err error, fallback string) Status {
	m.opt.Log.Warn("обновление не удалось", "error", err)
	f := failure(err, fallback)
	return m.settle(func(s *Status) { s.State, s.Error, s.Received, s.Command = StateFailed, f, 0, "" })
}

// Check спрашивает GitHub о последнем выпуске. Прежний выпуск забывается
// сразу: если проверка не удастся, предлагать пакет прошлой проверки нельзя.
func (m *Manager) Check(ctx context.Context) Status {
	ctx, st, ok := m.begin(ctx, func() bool { return m.st.State != StateUnsupported })
	if !ok {
		return st
	}
	defer m.end()
	m.mu.Lock()
	m.release, m.asset, m.file, m.sum = Release{}, Asset{}, "", ""
	st = m.update(func(s *Status) {
		*s = Status{Revision: s.Revision, State: StateChecking, Current: s.Current, Format: s.Format}
	})
	m.mu.Unlock()
	m.notify(st)

	r, err := m.client.Latest(ctx)
	if err != nil {
		return m.failed(err, "update.network")
	}
	if !Newer(r.Version, m.opt.Current) {
		return m.settle(func(s *Status) { s.State, s.Latest, s.NotesURL = StateCurrent, r.Version, r.NotesURL })
	}
	name, _ := m.naming.Asset(r.Version, m.opt.Format)
	a, ok := r.asset(name)
	if !ok {
		f := &Failure{Code: "update.no-package", Params: map[string]string{"version": r.Version, "package": name}}
		return m.settle(func(s *Status) { s.State, s.Error, s.Latest, s.NotesURL = StateFailed, f, r.Version, r.NotesURL })
	}
	how, _ := m.opt.Format.install()
	m.mu.Lock()
	m.release, m.asset = r, a
	st = m.update(func(s *Status) {
		s.State, s.Latest, s.NotesURL, s.Package, s.Size, s.Install = StateAvailable, r.Version, r.NotesURL, a.Name, a.Size, how
	})
	m.mu.Unlock()
	return st
}

// Download скачивает и сверяет пакет найденного выпуска. Работает из
// available и из failed, если выпуск известен (повтор после сбоя).
// Блокирует до конца; прервать — Cancel.
func (m *Manager) Download(ctx context.Context) Status {
	ctx, st, ok := m.begin(ctx, func() bool {
		return m.release.Version != "" && (m.st.State == StateAvailable || m.st.State == StateFailed)
	})
	if !ok {
		return st
	}
	defer m.end()
	m.mu.Lock()
	r, a := m.release, m.asset
	m.file, m.sum = "", ""
	st = m.update(func(s *Status) { s.State, s.Error, s.Received, s.Command = StateDownloading, nil, 0, "" })
	m.mu.Unlock()
	m.notify(st)

	file, sum, err := m.download(ctx, r, a)
	if err != nil {
		return m.failed(err, "update.write")
	}
	how, cmd := m.opt.Format.install()
	m.mu.Lock()
	m.file, m.sum = file, sum
	st = m.update(func(s *Status) {
		s.State, s.Received = StateReady, a.Size
		if how == InstallCommand {
			s.Command = cmd + " " + shellQuote(file)
		}
	})
	m.mu.Unlock()
	return st
}

// versionDir — имя каталога загрузки одной версии.
var versionDir = regexp.MustCompile(`^\d+\.\d+\.\d+$`)

func (m *Manager) download(ctx context.Context, r Release, a Asset) (string, string, error) {
	// Сумма — из файла сумм того же выпуска: его сверяет выпуск перед
	// публикацией. digest из API — дополнительная сверка.
	sumsName := m.naming.Sums(m.opt.Format)
	sa, ok := r.asset(sumsName)
	if !ok {
		return "", "", apperr.New("update.no-sums", "file", sumsName, "reason", "missing")
	}
	var sums strings.Builder
	if _, err := m.client.fetch(ctx, sa.URL, &sums, maxSumsBody, nil); err != nil {
		return "", "", err
	}
	want, ok := ParseSums(sums.String(), a.Name)
	if !ok {
		return "", "", apperr.New("update.no-sums", "file", sumsName, "reason", "entry")
	}
	if a.Digest != "" && a.Digest != want {
		return "", "", apperr.New("update.mismatch", "package", a.Name, "reason", "digest")
	}

	if m.opt.Dir == "" {
		return "", "", apperr.New("update.write", "reason", "no-dir")
	}
	if err := m.prune(r.Version); err != nil {
		return "", "", err
	}
	dir := filepath.Join(m.opt.Dir, r.Version)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", "", apperr.Wrap(err, "update.write")
	}
	tmp, err := os.CreateTemp(dir, a.Name+".*.part")
	if err != nil {
		return "", "", apperr.Wrap(err, "update.write")
	}
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name()) // после переименования файла под этим именем уже нет
	}()
	h := sha256.New()
	n, err := m.client.fetch(ctx, a.URL, io.MultiWriter(tmp, h), a.Size, func(n int64) {
		m.set(func(s *Status) { s.Received = n })
	})
	if err != nil {
		return "", "", err
	}
	if n != a.Size {
		return "", "", apperr.New("update.size", "reason", "short", "package", a.Name)
	}
	if hex.EncodeToString(h.Sum(nil)) != want {
		return "", "", apperr.New("update.mismatch", "package", a.Name, "reason", "sum")
	}
	if err := tmp.Sync(); err != nil {
		return "", "", apperr.Wrap(err, "update.write")
	}
	if err := tmp.Close(); err != nil {
		return "", "", apperr.Wrap(err, "update.write")
	}
	// Место готового пакета принадлежит Manager: что бы там ни лежало
	// (прежняя подменённая копия, каталог), оно уступает сверенному файлу.
	final := filepath.Join(dir, a.Name)
	if err := os.RemoveAll(final); err != nil {
		return "", "", apperr.Wrap(err, "update.write")
	}
	if err := os.Rename(tmp.Name(), final); err != nil {
		return "", "", apperr.Wrap(err, "update.write")
	}
	return final, want, nil
}

// prune удаляет загрузки других версий и недокачанные файлы этой. Трогает
// только каталоги с именем X.Y.Z: если Dir по ошибке укажет на чужой
// каталог, чужие файлы останутся.
func (m *Manager) prune(keep string) error {
	entries, err := os.ReadDir(m.opt.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return apperr.Wrap(err, "update.write")
	}
	for _, e := range entries {
		if !e.IsDir() || !versionDir.MatchString(e.Name()) {
			continue
		}
		path := filepath.Join(m.opt.Dir, e.Name())
		if e.Name() != keep {
			if err := os.RemoveAll(path); err != nil {
				return apperr.Wrap(err, "update.write")
			}
			continue
		}
		parts, _ := filepath.Glob(filepath.Join(path, "*.part"))
		for _, p := range parts {
			if err := os.Remove(p); err != nil {
				return apperr.Wrap(err, "update.write")
			}
		}
	}
	return nil
}

// Cancel прерывает идущую операцию. Прерванное скачивание удаляет .part
// и переводит статус в failed с кодом update.canceled; повтор разрешён.
func (m *Manager) Cancel() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cancel != nil {
		m.cancel()
	}
}

// Close прерывает идущую операцию и ждёт её завершения. После Close
// операции не начинаются.
func (m *Manager) Close() {
	m.mu.Lock()
	m.closed = true
	if m.cancel != nil {
		m.cancel()
	}
	m.mu.Unlock()
	m.wg.Wait()
}

// Install ставит готовый пакет средствами системы и возвращает способ
// установки. Перед этим файл сверяется ещё раз: его могли заменить или
// удалить. При расхождении статус возвращается в available — пакет нужно
// скачать заново. При InstallRun и InstallReplace приложение нужно закрыть.
func (m *Manager) Install(ctx context.Context) (Install, error) {
	ctx, _, ok := m.begin(ctx, func() bool { return m.st.State == StateReady })
	if !ok {
		return "", apperr.New("update.not-ready")
	}
	defer m.end()
	m.mu.Lock()
	file, sum, size := m.file, m.sum, m.asset.Size
	m.mu.Unlock()

	if err := verify(ctx, file, sum, size); err != nil {
		if errors.Is(err, context.Canceled) {
			return "", err // сверку прервали: пакет остаётся готовым
		}
		m.opt.Log.Warn("готовый пакет не прошёл сверку", "error", err)
		m.mu.Lock()
		m.file, m.sum = "", ""
		m.mu.Unlock()
		f := failure(err, "update.mismatch")
		m.settle(func(s *Status) { s.State, s.Error, s.Received, s.Command = StateAvailable, f, 0, "" })
		return "", err
	}
	how, _ := m.opt.Format.install()
	var err error
	switch {
	case m.opt.Opener == nil && how != InstallReplace:
		err = errors.New("не задан Opener")
	case how == InstallCommand, how == InstallReveal:
		err = m.opt.Opener.Reveal(ctx, file)
	case how == InstallOpen:
		err = m.opt.Opener.Open(ctx, file)
	case how == InstallRun:
		err = m.opt.Opener.Run(ctx, file)
	case how == InstallReplace:
		err = m.replaceAppImage(file)
	}
	if err != nil {
		m.opt.Log.Warn("установка не удалась", "error", err)
		var ae *apperr.Error
		if errors.As(err, &ae) {
			return "", ae
		}
		return "", apperr.Wrap(err, "update.launch")
	}
	return how, nil
}

// verify сверяет готовый пакет: обычный файл заявленного размера с
// ожидаемой суммой.
func verify(ctx context.Context, file, want string, size int64) error {
	bad := func(err error, reason string) error {
		return apperr.Wrap(err, "update.mismatch", "package", filepath.Base(file), "reason", reason)
	}
	info, err := os.Lstat(file)
	if err != nil {
		return bad(err, "missing")
	}
	if !info.Mode().IsRegular() || info.Size() != size {
		return bad(nil, "changed")
	}
	f, err := os.Open(file)
	if err != nil {
		return bad(err, "missing")
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, io.LimitReader(f, size+1)); err != nil {
		return bad(err, "changed")
	}
	if ctx.Err() != nil {
		return apperr.Wrap(context.Canceled, "update.canceled")
	}
	if hex.EncodeToString(h.Sum(nil)) != want {
		return bad(nil, "changed")
	}
	return nil
}

// shellQuote — путь для команды в POSIX-оболочке: команды установки бывают
// только у пакетов Linux.
func shellQuote(p string) string {
	if p != "" && strings.Trim(p, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789/._-+") == "" {
		return p
	}
	return "'" + strings.ReplaceAll(p, "'", `'\''`) + "'"
}
