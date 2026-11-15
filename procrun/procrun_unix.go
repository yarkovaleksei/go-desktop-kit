//go:build unix

package procrun

import (
	"os"
	"os/exec"
	"syscall"
)

// prepare делает программу лидером собственной группы процессов: так KillTree
// одним сигналом завершает и её потомков. На Linux программа ещё и завершается
// вместе с приложением (bindToParent); привязка надёжна только при запуске
// через start. Остальные поля SysProcAttr сохраняются.
func prepare(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
	cmd.SysProcAttr.Pgid = 0
	bindToParent(cmd.SysProcAttr)
}

// KillTree посылает SIGKILL всей группе процесса; если группы нет (процесс
// запущен не через Exec), завершает только сам процесс. Возвращает
// os.ErrProcessDone, если завершать нечего. Вызывать до Wait: после
// освобождения pid может достаться другой программе.
func KillTree(p *os.Process) error {
	if p == nil || p.Pid <= 0 {
		return os.ErrProcessDone
	}
	if err := syscall.Kill(-p.Pid, syscall.SIGKILL); err == nil {
		return nil
	}
	return p.Kill()
}

// unbind отделяет программу Spawn от приложения: свой сеанс, без Pdeathsig и
// без группы процессов приложения.
func unbind(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setsid = true
}

// StartDetached запускает программу в отдельном сеансе без потоков ввода-вывода
// и сразу отпускает её: она переживает выход приложения и не попадает под
// KillTree. Нужна помощникам, которые работают после закрытия окна, например
// перезапуску после обновления.
func StartDetached(cmd *exec.Cmd) error {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setsid = true
	cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, nil, nil
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
