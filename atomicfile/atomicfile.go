// Package atomicfile атомарно записывает файлы и JSON: читатель видит либо прежний файл, либо новый целиком.
//
// Данные пишутся во временный файл в том же каталоге (тот же том, поэтому
// переименование атомарно), сбрасываются на диск и переименовываются поверх
// цели; на Linux и macOS после этого сбрасывается и каталог, чтобы замена
// пережила сбой питания. Сбой на любом шаге оставляет прежний файл целым,
// а временный файл удаляется. На Windows переименование поверх файла, который
// держит открытым другой процесс, повторяется несколько раз, затем WriteFile
// возвращает ошибку с ErrBusy.
//
// Каталоги пакет не создаёт: запись в несуществующий каталог — ошибка.
// Символическая ссылка на месте цели заменяется обычным файлом.
package atomicfile

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// ErrBusy — файл занят другим процессом и не заменён (только Windows).
var ErrBusy = errors.New("atomicfile: файл занят другим процессом")

// JSONPerm — права нового файла, который создаёт WriteJSON.
const JSONPerm fs.FileMode = 0o600

// tmpSuffix — окончание имён временных файлов: «.<имя>.<случайное>.tmp».
const tmpSuffix = ".tmp"

// writeData — точка подмены для тестов сбоя посреди записи; в работе не меняется.
var writeData = func(f *os.File, data []byte) error {
	_, err := f.Write(data)
	return err
}

// WriteFile атомарно заменяет содержимое файла path. Права perm (с учётом umask)
// получает новый файл; у существующего файла права сохраняются.
func WriteFile(path string, data []byte, perm fs.FileMode) error {
	if err := writeFile(path, data, perm); err != nil {
		return fmt.Errorf("atomicfile: запись %s: %w", path, err)
	}
	return nil
}

func writeFile(path string, data []byte, perm fs.FileMode) error {
	dir := filepath.Dir(path)
	keep := fs.FileMode(0)
	if info, statErr := os.Stat(path); statErr == nil {
		if !info.Mode().IsRegular() {
			return errors.New("цель не обычный файл")
		}
		keep = info.Mode().Perm()
	}

	suffix := make([]byte, 8)
	if _, err := rand.Read(suffix); err != nil {
		return err
	}
	tmp := filepath.Join(dir, "."+filepath.Base(path)+"."+hex.EncodeToString(suffix)+tmpSuffix)
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm.Perm())
	if err != nil {
		return err
	}
	renamed := false
	defer func() {
		if !renamed {
			_ = os.Remove(tmp)
		}
	}()

	err = writeData(f, data)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil && keep != 0 {
		// Права прежнего файла переносятся точно, без umask.
		err = os.Chmod(tmp, keep)
	}
	if err != nil {
		return err
	}
	if err := rename(tmp, path); err != nil {
		return err
	}
	renamed = true
	syncDir(dir)
	return nil
}

// WriteJSON атомарно записывает v как JSON: отступ в два пробела, перевод строки
// в конце, HTML-символы не экранируются. Новый файл получает права JSONPerm.
// Ошибка сериализации файл не трогает.
func WriteJSON(path string, v any) error {
	data, err := MarshalJSON(v)
	if err != nil {
		return fmt.Errorf("atomicfile: сериализация %s: %w", path, err)
	}
	return WriteFile(path, data, JSONPerm)
}

// MarshalJSON возвращает байты в формате WriteJSON.
func MarshalJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// ReadJSON читает JSON из path в v. Отсутствующий файл — (false, nil), чтобы
// вызывающий подставил умолчания. Файл, который есть, но не читается или
// не разбирается, — (true, ошибка): его нельзя молча перезаписывать.
func ReadJSON(path string, v any) (found bool, err error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return true, fmt.Errorf("atomicfile: чтение %s: %w", path, err)
	}
	if err := json.Unmarshal(data, v); err != nil {
		return true, fmt.Errorf("atomicfile: разбор %s: %w", path, err)
	}
	return true, nil
}
