// Package settings хранит настройки приложения в JSON-файле с версией формата и защитой от испорченного файла.
//
// Файл имеет вид {"version": N, "data": {...}}. Отсутствующий файл — не ошибка:
// Load возвращает умолчания. Файл, которым нельзя воспользоваться (не читается,
// не разбирается, не в формате хранилища или записан более новой версией
// приложения), не перезаписывается: Load возвращает умолчания вместе с ошибкой,
// а Save отказывает, пока файл не исправят или не удалят. Ключи, которых нет
// в файле, получают значения из умолчаний.
//
// Запись атомарная (atomicfile): каталог создаётся с правами 0700, файл — 0600.
// Методы Store безопасны для одновременного вызова.
package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/yarkovaleksei/go-desktop-kit/atomicfile"
)

// ErrBroken — файл настроек есть, но не читается или не разбирается.
var ErrBroken = errors.New("settings: файл настроек повреждён и не будет перезаписан")

// ErrNewerVersion — файл записан более новой версией приложения.
var ErrNewerVersion = errors.New("settings: файл настроек записан более новой версией")

// dirPerm — права каталога настроек, если его приходится создать.
const dirPerm = 0o700

// envelope — формат файла.
type envelope struct {
	Version int             `json:"version"`
	Data    json.RawMessage `json:"data"`
}

// Store читает и атомарно записывает файл настроек типа T.
type Store[T any] struct {
	path     string
	version  int
	defaults func() T

	mu     sync.Mutex
	broken bool
}

// New создаёт хранилище файла path с текущей версией формата version (от 1).
// defaults возвращает настройки первого запуска; nil — нулевое значение T.
// Каждый вызов defaults должен возвращать новое значение, не разделяющее
// срезы и словари с предыдущими.
func New[T any](path string, version int, defaults func() T) *Store[T] {
	if version < 1 {
		panic("settings: версия формата должна быть не меньше 1")
	}
	if defaults == nil {
		defaults = func() T { var zero T; return zero }
	}
	return &Store[T]{path: path, version: version, defaults: defaults}
}

// Path возвращает путь к файлу настроек.
func (s *Store[T]) Path() string { return s.path }

// Broken сообщает, что при последнем Load или Save файл оказался непригодным
// (ErrBroken или ErrNewerVersion) и Save его не перезапишет.
func (s *Store[T]) Broken() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.broken
}

// Load читает настройки. Нет файла — умолчания без ошибки. Непригодный файл —
// умолчания и ошибка с ErrBroken или ErrNewerVersion; Broken после этого true.
// Каждый вызов возвращает новое значение, прочитанное из файла.
func (s *Store[T]) Load() (T, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, err := s.read()
	s.broken = err != nil
	if err != nil {
		return s.defaults(), err
	}
	return v, nil
}

// Save атомарно записывает настройки. Перед записью проверяет файл на диске:
// непригодный файл (в том числе испорченный после Load) не перезаписывается,
// и Save возвращает ошибку с ErrBroken или ErrNewerVersion. Исправленный
// или удалённый файл снова разрешает запись.
func (s *Store[T]) Save(v T) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.read(); err != nil {
		s.broken = true
		return err
	}
	s.broken = false

	data, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("settings: сериализация настроек: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(s.path), dirPerm); err != nil {
		return fmt.Errorf("settings: каталог настроек: %w", err)
	}
	return atomicfile.WriteJSON(s.path, envelope{Version: s.version, Data: data})
}

// read читает файл. Нет файла — умолчания без ошибки.
func (s *Store[T]) read() (T, error) {
	var env envelope
	found, err := atomicfile.ReadJSON(s.path, &env)
	if !found {
		return s.defaults(), nil
	}
	if err != nil {
		return s.defaults(), fmt.Errorf("%w: %w", ErrBroken, err)
	}
	if env.Version < 1 {
		return s.defaults(), fmt.Errorf("%w: %s: нет версии формата", ErrBroken, s.path)
	}
	if env.Version > s.version {
		return s.defaults(), fmt.Errorf("%w: %s: версия %d, известна %d", ErrNewerVersion, s.path, env.Version, s.version)
	}
	v := s.defaults()
	if len(env.Data) > 0 {
		if err := json.Unmarshal(env.Data, &v); err != nil {
			return s.defaults(), fmt.Errorf("%w: %s: %w", ErrBroken, s.path, err)
		}
	}
	return v, nil
}
