// Package smoke записывает отчёт проверки запуска: окно открылось и фронтенд ответил.
//
// Исход проверки один, но прийти он может с трёх сторон — от фронтенда,
// от таймера и от завершения приложения. Result принимает первый и игнорирует
// остальные, так что поздний успех не перезаписывает таймаут. Запись файла —
// часть проверки: если отчёт не записан, проверка не пройдена.
//
// Отчёт пишется только в явно указанный файл, профиль пользователя не трогается.
// Таймаут и завершение приложения — забота вызывающего (main.go приложения).
package smoke

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// Права отчёта и каталога, если его приходится создать.
const (
	filePerm = 0o600
	dirPerm  = 0o700
)

// Report — содержимое отчёта. Passed вычисляет Complete: проверка пройдена,
// если фронтенд ответил и ошибки нет.
type Report struct {
	Passed        bool   `json:"passed"`
	App           string `json:"app"`
	Version       string `json:"version"`
	FrontendReady bool   `json:"frontendReady"`
	Error         string `json:"error,omitempty"`
}

// Result принимает единственный исход проверки. Методы безопасны
// для одновременного вызова.
type Result struct {
	mu         sync.Mutex
	reportPath string
	done       bool
	passed     bool
}

// New создаёт получателя отчёта для файла reportPath. Файл не создаётся
// до вызова Complete.
func New(reportPath string) *Result { return &Result{reportPath: reportPath} }

// Complete записывает первый исход проверки; последующие вызовы ничего
// не делают и возвращают nil. Ошибка записи отчёта возвращается и делает
// проверку непройденной.
func (r *Result) Complete(rep Report) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.done {
		return nil
	}
	r.done = true
	rep.Passed = rep.FrontendReady && rep.Error == ""
	if err := write(r.reportPath, rep); err != nil {
		return fmt.Errorf("smoke: запись отчёта: %w", err)
	}
	r.passed = rep.Passed
	return nil
}

// Done сообщает, что исход уже принят.
func (r *Result) Done() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.done
}

// Passed сообщает, что исход принят, отчёт записан и проверка пройдена.
func (r *Result) Passed() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.done && r.passed
}

func write(path string, rep Report) error {
	if path == "" {
		return errors.New("путь отчёта не задан")
	}
	data, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), dirPerm); err != nil {
		return err
	}
	if err := os.WriteFile(path, append(data, '\n'), filePerm); err != nil {
		return err
	}
	// os.WriteFile не меняет права существующего файла.
	return os.Chmod(path, filePerm)
}
