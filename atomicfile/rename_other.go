//go:build !windows

package atomicfile

import "os"

// rename на Linux и macOS атомарно заменяет файл, даже если его держит открытым
// другой процесс.
func rename(from, to string) error { return os.Rename(from, to) }

// syncDir сбрасывает каталог, чтобы переименование пережило сбой питания.
// Это усиление: ошибка не отменяет уже выполненную замену.
func syncDir(dir string) {
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
}
