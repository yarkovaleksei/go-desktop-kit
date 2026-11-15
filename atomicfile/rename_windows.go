//go:build windows

package atomicfile

import (
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"
)

// Коды ошибок Windows, когда файл открыт другим процессом.
const (
	errorAccessDenied     syscall.Errno = 5
	errorSharingViolation syscall.Errno = 32
)

// Повторы переименования занятого файла: всего около секунды.
const (
	renameAttempts = 10
	renamePause    = 100 * time.Millisecond
)

// rename на Windows не заменяет файл, пока его держит открытым другой процесс:
// повторяем с паузой, затем сообщаем ErrBusy.
func rename(from, to string) error {
	var err error
	for attempt := 0; attempt < renameAttempts; attempt++ {
		if err = os.Rename(from, to); err == nil {
			return nil
		}
		var errno syscall.Errno
		if !errors.As(err, &errno) || (errno != errorAccessDenied && errno != errorSharingViolation) {
			return err
		}
		time.Sleep(renamePause)
	}
	return fmt.Errorf("%w: %w", ErrBusy, err)
}

// syncDir на Windows ничего не делает: каталог нельзя сбросить через дескриптор.
func syncDir(string) {}
