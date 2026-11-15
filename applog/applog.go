// Package applog ведёт технический журнал приложения: файл с ротацией по размеру, память о последних предупреждениях и признак незавершённого прошлого сеанса.
//
// Журнал — текстовый формат slog, файл дописывается; при превышении MaxSize
// он переименовывается в <Path>.1 (прежний .1 заменяется), и запись идёт в
// новый файл. Каталог создаётся с правами 0700, файлы — 0600: в журнале могут
// быть пути и имена пользователя.
//
// Рядом с журналом лежит маркер сеанса session.json. Open записывает его
// «незавершённым», Close — «завершённым». Если при следующем Open маркер
// остался незавершённым, прошлый сеанс оборвался (сбой, kill -9), и
// PreviousCrash это сообщает.
//
// Секреты маскирует тот, кто пишет (например, procrun.Logged): сюда попадают
// уже безопасные строки. Если Open вернул ошибку, вызывающий пишет в stderr —
// приложение из-за журнала не падает.
package applog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/yarkovaleksei/go-desktop-kit/atomicfile"
)

const (
	// DefaultMaxSize — размер файла по умолчанию, после которого он уходит в .1.
	DefaultMaxSize = 2 << 20
	// DefaultRecent — сколько последних предупреждений и ошибок помнить по умолчанию.
	DefaultRecent = 20
	// MarkerName — имя файла маркера сеанса в каталоге журнала.
	MarkerName = "session.json"

	dirPerm  = 0o700
	filePerm = 0o600
)

// now подменяется в тестах.
var now = time.Now

// Options — параметры журнала. Нулевые MaxSize и Recent означают значения по
// умолчанию; Level по умолчанию — slog.LevelInfo.
type Options struct {
	Path    string // путь к файлу журнала, например <logs>/app.log
	MaxSize int64
	Recent  int
	Level   slog.Level
}

// Entry — запомненное предупреждение или ошибка: сообщение и атрибуты одной
// строкой, как в файле.
type Entry struct {
	Time    time.Time `json:"time"`
	Level   string    `json:"level"`
	Message string    `json:"message"`
}

// Crash — прошлый сеанс не завершился штатно. StartedAt нулевой, если маркер
// повреждён.
type Crash struct {
	StartedAt time.Time `json:"startedAt"`
}

// marker — содержимое session.json.
type marker struct {
	StartedAt time.Time `json:"startedAt"`
	Clean     bool      `json:"clean"`
}

// Log — открытый журнал. Методы безопасны для одновременного вызова.
type Log struct {
	file   *rotatingFile
	logger *slog.Logger
	recent *recent
	crash  *Crash

	mu         sync.Mutex
	markerPath string
	marker     marker
	closed     bool
}

// Open открывает журнал для дописывания, читает маркер прошлого сеанса и
// записывает маркер нового.
func Open(o Options) (*Log, error) {
	if o.Path == "" {
		return nil, errors.New("не указан путь журнала")
	}
	if o.MaxSize <= 0 {
		o.MaxSize = DefaultMaxSize
	}
	if o.Recent <= 0 {
		o.Recent = DefaultRecent
	}
	dir := filepath.Dir(o.Path)
	if err := os.MkdirAll(dir, dirPerm); err != nil {
		return nil, fmt.Errorf("создание каталога журнала: %w", err)
	}
	l := &Log{
		recent:     &recent{limit: o.Recent},
		markerPath: filepath.Join(dir, MarkerName),
		marker:     marker{StartedAt: now().UTC()},
	}
	crash, err := readCrash(l.markerPath)
	if err != nil {
		return nil, err
	}
	l.crash = crash
	if l.file, err = openRotating(o.Path, o.MaxSize); err != nil {
		return nil, fmt.Errorf("открытие журнала: %w", err)
	}
	if err := l.writeMarker(); err != nil {
		l.file.close()
		return nil, err
	}
	text := slog.NewTextHandler(l.file, &slog.HandlerOptions{Level: o.Level})
	l.logger = slog.New(&recentHandler{Handler: text, recent: l.recent})
	return l, nil
}

// readCrash сообщает о незавершённом прошлом сеансе. Нет маркера — первый
// запуск; повреждённый маркер — сбой во время его записи или раньше.
func readCrash(path string) (*Crash, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("чтение маркера сеанса: %w", err)
	}
	var m marker
	if json.Unmarshal(data, &m) != nil {
		return &Crash{}, nil
	}
	if m.Clean {
		return nil, nil
	}
	return &Crash{StartedAt: m.StartedAt}, nil
}

// writeMarker атомарно заменяет маркер: после сбоя не остаётся половины записи.
func (l *Log) writeMarker() error {
	data, err := atomicfile.MarshalJSON(l.marker)
	if err != nil {
		return err
	}
	if err := atomicfile.WriteFile(l.markerPath, data, filePerm); err != nil {
		return fmt.Errorf("запись маркера сеанса: %w", err)
	}
	return nil
}

// Logger возвращает логгер журнала. После Close записи отбрасываются.
func (l *Log) Logger() *slog.Logger { return l.logger }

// Recent возвращает последние предупреждения и ошибки этого сеанса, новые — первыми.
func (l *Log) Recent() []Entry { return l.recent.entries() }

// PreviousCrash возвращает сведения о прошлом сеансе, если он не завершился
// штатно, иначе nil. Значение одно на весь сеанс.
func (l *Log) PreviousCrash() *Crash { return l.crash }

// Close помечает сеанс завершённым и закрывает файл. Повторный вызов безопасен:
// его можно звать и из defer, и из ServiceShutdown.
func (l *Log) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return nil
	}
	l.closed = true
	l.marker.Clean = true
	return errors.Join(l.writeMarker(), l.file.close())
}

// rotatingFile — файл журнала с ротацией по размеру.
type rotatingFile struct {
	mu   sync.Mutex
	path string
	max  int64
	f    *os.File
	size int64
}

func openRotating(path string, max int64) (*rotatingFile, error) {
	w := &rotatingFile{path: path, max: max}
	if err := w.open(); err != nil {
		return nil, err
	}
	return w, nil
}

func (w *rotatingFile) open() error {
	f, err := os.OpenFile(w.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, filePerm)
	if err != nil {
		return err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}
	w.f, w.size = f, info.Size()
	return nil
}

func (w *rotatingFile) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.f == nil {
		// Журнал закрыт: запись отбрасывается, а не падает.
		return len(p), nil
	}
	if w.size > 0 && w.size+int64(len(p)) > w.max {
		w.f.Close()
		w.f = nil
		// Ошибку переименования не возвращаем: лучше дописать в прежний файл,
		// чем потерять запись (на Windows файл может держать другой процесс).
		_ = os.Rename(w.path, w.path+".1")
		if err := w.open(); err != nil {
			return 0, err
		}
	}
	n, err := w.f.Write(p)
	w.size += int64(n)
	return n, err
}

func (w *rotatingFile) close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.f == nil {
		return nil
	}
	err := w.f.Close()
	w.f = nil
	return err
}

// recent помнит не больше limit последних записей уровня Warn и выше.
type recent struct {
	mu    sync.Mutex
	limit int
	list  []Entry
}

func (r *recent) add(e Entry) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.list = append(r.list, e)
	if len(r.list) > r.limit {
		r.list = slices.Delete(r.list, 0, len(r.list)-r.limit)
	}
}

func (r *recent) entries() []Entry {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := slices.Clone(r.list)
	slices.Reverse(out)
	return out
}

// recentHandler пишет запись дальше и копирует предупреждения и ошибки в recent.
type recentHandler struct {
	slog.Handler
	recent *recent
	attrs  []slog.Attr
	group  string
}

func (h *recentHandler) Handle(ctx context.Context, r slog.Record) error {
	if r.Level >= slog.LevelWarn {
		msg := r.Message
		add := func(prefix string) func(slog.Attr) bool {
			return func(a slog.Attr) bool {
				if prefix != "" {
					a.Key = prefix + "." + a.Key
				}
				msg += " " + a.String()
				return true
			}
		}
		for _, a := range h.attrs {
			add("")(a)
		}
		r.Attrs(add(h.group))
		h.recent.add(Entry{Time: r.Time, Level: r.Level.String(), Message: msg})
	}
	return h.Handler.Handle(ctx, r)
}

// WithAttrs передаёт атрибуты обработчику файла как есть (группу он учтёт
// сам), а для recent запоминает их с именем группы в ключе.
func (h *recentHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	own := slices.Clone(h.attrs)
	for _, a := range attrs {
		if h.group != "" {
			a.Key = h.group + "." + a.Key
		}
		own = append(own, a)
	}
	return &recentHandler{Handler: h.Handler.WithAttrs(attrs), recent: h.recent, attrs: own, group: h.group}
}

func (h *recentHandler) WithGroup(name string) slog.Handler {
	group := name
	if h.group != "" {
		group = h.group + "." + name
	}
	return &recentHandler{Handler: h.Handler.WithGroup(name), recent: h.recent, attrs: h.attrs, group: group}
}
