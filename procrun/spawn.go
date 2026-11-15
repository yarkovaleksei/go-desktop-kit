package procrun

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"sync"
	"time"
)

// Spawn запускает программу вне привязки к жизни приложения и ждёт её не
// дольше wait. Так открываются файлы, папки, адреса и терминал: xdg-open вне
// GNOME и KDE ждёт закрытия открытой программы, и ни таймаут, ни выход
// приложения не должны её убивать (D-044).
//
// Если программа завершилась за wait, Result содержит код и захваченный вывод,
// а running == false; ненулевой код, как и у Exec, не ошибка. Если она ещё
// работает, running == true, Result пуст, а процесс забирается в фоне, когда
// завершится. Программа не останавливается ни по Command.Timeout (он не
// применяется), ни по отмене ctx: отмена прерывает только ожидание и
// возвращает ErrCanceled. OnOutput может вызываться и после возврата Spawn.
//
// В отличие от Exec программа не входит в группу процессов приложения и в
// объект задания: на Unix у неё свой сеанс, на Windows — своя группа
// процессов, окно консоли у консольной программы не создаётся.
func Spawn(ctx context.Context, c Command, wait time.Duration) (res Result, running bool, err error) {
	res = Result{Code: -1}
	if c.Path == "" {
		return res, false, errors.New("не указан исполняемый файл")
	}
	if ctx.Err() != nil {
		return res, false, canceled(ctx)
	}
	cmd := exec.Command(c.Path, c.Args...)
	cmd.Dir = c.Dir
	cmd.Env = c.Env
	cmd.Stdin = c.Stdin
	cmd.WaitDelay = waitDelay
	unbind(cmd)
	var mu sync.Mutex
	stdout := &stream{mu: &mu, name: Stdout, limit: c.StdoutLimit, on: c.OnOutput}
	stderr := &stream{mu: &mu, name: Stderr, limit: c.StderrLimit, on: c.OnOutput}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		return res, false, fmt.Errorf("не удалось запустить %s: %w", c.Path, err)
	}
	done := make(chan struct{})
	go func() {
		// Wait забирает процесс и в том случае, когда Spawn уже вернулся.
		_ = cmd.Wait()
		close(done)
	}()
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-done:
		res.Code = cmd.ProcessState.ExitCode()
		res.Stdout, res.StdoutTruncated = stdout.tail()
		res.Stderr, res.StderrTruncated = stderr.tail()
		return res, false, nil
	case <-timer.C:
		return res, true, nil
	case <-ctx.Done():
		return res, true, canceled(ctx)
	}
}
