package updater

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/yarkovaleksei/go-desktop-kit/apperr"
	"github.com/yarkovaleksei/go-desktop-kit/internal/appimageenv"
	"github.com/yarkovaleksei/go-desktop-kit/procrun"
)

// replaceAppImage ставит скачанный AppImage на место запущенного и
// запускает помощника, который откроет новый файл после выхода приложения.
// Путь остаётся прежним: на него ссылаются ярлык, автозапуск и профиль
// AppArmor. Запущенный процесс работает со старым inode и замены не замечает.
func (m *Manager) replaceAppImage(file string) error {
	if m.opt.AppImage == "" {
		return apperr.New("update.launch", "reason", "no-appimage")
	}
	target, err := filepath.EvalSymlinks(m.opt.AppImage)
	if err != nil {
		return apperr.Wrap(err, "update.launch", "reason", "replace")
	}
	if err := replaceFile(file, target); err != nil {
		return apperr.Wrap(err, "update.launch", "reason", "replace")
	}
	if err := m.relaunch(target); err != nil {
		return apperr.Wrap(err, "update.launch", "reason", "relaunch")
	}
	return nil
}

// replaceFile копирует file во временный файл рядом с target, даёт ему
// права 0755 и переименовывает поверх target. Замена атомарна: target
// всегда либо старый, либо новый целиком. target должен быть обычным файлом.
func replaceFile(file, target string) (err error) {
	info, err := os.Lstat(target)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return &os.PathError{Op: "replace", Path: target, Err: os.ErrInvalid}
	}
	src, err := os.Open(file)
	if err != nil {
		return err
	}
	defer src.Close()
	dir := filepath.Dir(target)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(target)+".*.update")
	if err != nil {
		return err
	}
	defer func() {
		_ = tmp.Close()
		if err != nil {
			_ = os.Remove(tmp.Name())
		}
	}()
	if _, err = io.Copy(tmp, src); err != nil {
		return err
	}
	if err = tmp.Chmod(0o755); err != nil {
		return err
	}
	if err = tmp.Sync(); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	if err = os.Rename(tmp.Name(), target); err != nil {
		return err
	}
	if d, derr := os.Open(dir); derr == nil {
		_ = d.Sync() // переименование переживёт сбой питания
		_ = d.Close()
	}
	return nil
}

// relaunchArgs — аргументы bash: дождаться выхода процесса pid, закрыть
// унаследованные дескрипторы и запустить appImage с аргументами args.
// GTK и WebKit открывают файлы без CLOEXEC; без закрытия старый AppImage
// оставался бы смонтирован, пока работает новый. bash, а не sh: dash не
// закрывает дескрипторы с номером больше 9.
func relaunchArgs(pid int, appImage string, args ...string) []string {
	script := strings.Join([]string{
		`while kill -0 "$1" 2>/dev/null; do sleep 0.2; done`,
		`for fd in /proc/$$/fd/*; do fd=${fd##*/}; [ "$fd" -gt 2 ] && eval "exec $fd<&-"; done 2>/dev/null`,
		`shift`,
		`exec "$@"`,
	}, "\n")
	return append([]string{"-c", script, "updater-relaunch", strconv.Itoa(pid), appImage}, args...)
}

// relaunchCommand — команда помощника перезапуска с окружением env без
// следов прежнего монтирования: AppRun дописывает пути точки монтирования
// в PATH и другие списки, и новый процесс искал бы библиотеки в исчезнувшем
// каталоге. APPIMAGE, APPDIR, ARGV0 и OWD новый AppImage задаст себе сам.
func relaunchCommand(pid int, appImage string, env []string) *exec.Cmd {
	cmd := exec.Command("/bin/bash", relaunchArgs(pid, appImage)...)
	cmd.Env = appimageenv.Clean(env)
	return cmd
}

// startRelaunch запускает помощника отдельно от приложения: он переживает
// его выход, ввод и вывод у него — /dev/null.
func startRelaunch(appImage string) error {
	return procrun.StartDetached(relaunchCommand(os.Getpid(), appImage, os.Environ()))
}
