// Package procrun запускает внешние программы без shell: с отменой через context, таймаутом, ограниченным захватом вывода и завершением всего дерева процессов.
//
// Ненулевой код завершения — не ошибка запуска: он лежит в Result.Code, а Run
// возвращает ошибку, только если программа не запустилась, остановлена отменой
// (ErrCanceled), собственным таймаутом команды (ErrTimeout) или её вывод не
// закрылся вовремя.
//
// Отмена и таймаут завершают программу вместе с потомками: на Unix — всю группу
// процессов, на Windows — дерево через taskkill. Аварийное завершение приложения
// тоже не оставляет сирот: на Linux программа получает SIGKILL по смерти
// родителя, на Windows её закрывает объект задания приложения. На Windows
// консольные программы запускаются без окна консоли. StartDetached намеренно
// запускает программу вне этой привязки.
package procrun

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"sync"
	"sync/atomic"
	"time"
)

// Имена потоков в Command.OnOutput.
const (
	Stdout = "stdout"
	Stderr = "stderr"
)

// waitDelay ограничивает ожидание закрытия вывода после выхода или остановки
// программы: потомок, который отделился от группы и держит stdout, не должен
// навсегда задерживать Run.
const waitDelay = time.Second

var (
	// ErrCanceled — программа остановлена отменой context вызывающего. Ошибка Run
	// оборачивает и её, и причину отмены (context.Cause), поэтому errors.Is
	// срабатывает и для ErrCanceled, и для context.Canceled или DeadlineExceeded.
	ErrCanceled = errors.New("выполнение остановлено")
	// ErrTimeout — истёк собственный Command.Timeout, а не deadline вызывающего.
	ErrTimeout = errors.New("превышено время выполнения")
)

// errTimeoutCause отличает собственный таймаут команды от отмены вызывающего.
var errTimeoutCause = errors.New("таймаут команды")

// Command описывает один запуск. Нулевые поля означают поведение по умолчанию:
// наследуемое окружение, текущий каталог процесса, пустой stdin, без таймаута
// и без захвата вывода.
type Command struct {
	// Path — путь к исполняемому файлу. Голое имя ищется в PATH, как у os/exec;
	// shell не применяется, аргументы передаются как есть.
	Path string
	Args []string
	Dir  string
	// Env — полное окружение программы; nil наследует окружение приложения.
	Env   []string
	Stdin io.Reader
	// Timeout — собственный лимит запуска; 0 — без лимита, действует только context.
	Timeout time.Duration
	// StdoutLimit и StderrLimit — сколько последних байт потока сохранить в Result;
	// 0 — поток не захватывается, но передаётся в OnOutput.
	StdoutLimit, StderrLimit int64
	// OnOutput получает фрагменты вывода по мере поступления; stream — Stdout или
	// Stderr. Вызовы никогда не идут параллельно. Фрагмент нельзя хранить после
	// возврата: буфер переиспользуется. Фрагмент может разрезать символ UTF-8.
	OnOutput func(stream string, chunk []byte)
}

// Result — код завершения и захваченные хвосты вывода. Он заполняется и при
// ошибке: по нему видно, что программа успела вывести до остановки.
type Result struct {
	// Code — код завершения; -1, если программа не запустилась, убита сигналом
	// или остановлена отменой или таймаутом.
	Code                             int
	Stdout, Stderr                   []byte
	StdoutTruncated, StderrTruncated bool
}

// Runner запускает команды. Интерфейс нужен, чтобы подменять программы в тестах.
type Runner interface {
	Run(ctx context.Context, c Command) (Result, error)
}

// Exec — Runner на базе os/exec.
type Exec struct{}

// Run запускает программу и ждёт её завершения вместе с копированием вывода.
//
// Порядок ошибок: уже отменённый context — ErrCanceled без запуска; ошибка
// запуска — обёртка исходной ошибки (errors.Is(err, exec.ErrNotFound) и т. п.);
// остановка отменой или таймаутом — ErrCanceled или ErrTimeout, даже если
// программа успела выйти между сигналом и ожиданием. Потомки завершаются
// только при отмене и таймауте: штатный выход программы их не трогает.
func (Exec) Run(ctx context.Context, c Command) (Result, error) {
	result := Result{Code: -1}
	if c.Path == "" {
		return result, errors.New("не указан исполняемый файл")
	}
	if ctx.Err() != nil {
		return result, canceled(ctx)
	}
	runCtx, cancel := ctx, context.CancelFunc(func() {})
	if c.Timeout > 0 {
		runCtx, cancel = context.WithTimeoutCause(ctx, c.Timeout, errTimeoutCause)
	}
	defer cancel()

	cmd := exec.CommandContext(runCtx, c.Path, c.Args...)
	cmd.Dir = c.Dir
	cmd.Env = c.Env
	cmd.Stdin = c.Stdin
	cmd.WaitDelay = waitDelay
	prepare(cmd)
	var killed atomic.Bool
	// os/exec вызывает Cancel только до возврата Wait: процесс ещё не освобождён,
	// и его pid (на Windows — handle) принадлежит именно этой программе.
	cmd.Cancel = func() error {
		err := KillTree(cmd.Process)
		if err == nil {
			killed.Store(true)
		}
		return err
	}
	var mu sync.Mutex
	stdout := &stream{mu: &mu, name: Stdout, limit: c.StdoutLimit, on: c.OnOutput}
	stderr := &stream{mu: &mu, name: Stderr, limit: c.StderrLimit, on: c.OnOutput}
	cmd.Stdout = stdout
	cmd.Stderr = stderr

	// start привязывает программу к жизни приложения: на Linux — запуском на
	// постоянном потоке с Pdeathsig, на Windows — объектом задания.
	if err := start(cmd); err != nil {
		if ctx.Err() != nil {
			return result, canceled(ctx)
		}
		return result, fmt.Errorf("не удалось запустить %s: %w", c.Path, err)
	}
	err := cmd.Wait()
	result.Stdout, result.StdoutTruncated = stdout.tail()
	result.Stderr, result.StderrTruncated = stderr.tail()
	state := cmd.ProcessState
	if state != nil {
		result.Code = state.ExitCode()
	}
	if killed.Load() || (runCtx.Err() != nil && (state == nil || !state.Success())) {
		result.Code = -1
		if ctx.Err() == nil && errors.Is(context.Cause(runCtx), errTimeoutCause) {
			return result, fmt.Errorf("%w (%s)", ErrTimeout, c.Timeout)
		}
		return result, canceled(ctx)
	}
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		// Вывод не закрылся за waitDelay или копирование не удалось: результат
		// может быть неполным, поэтому успехом он не считается.
		return result, fmt.Errorf("вывод %s не завершился: %w", c.Path, err)
	}
	return result, nil
}

// canceled оборачивает ErrCanceled причиной отмены вызывающего.
func canceled(ctx context.Context) error {
	return fmt.Errorf("%w: %w", ErrCanceled, context.Cause(ctx))
}

// stream передаёт вывод в OnOutput и хранит хвост не больше limit байт.
// Общий mu сериализует оба потока: OnOutput никогда не вызывается параллельно.
// Память ограничена примерно 2*limit: буфер сжимается, когда вдвое превышает лимит.
type stream struct {
	mu        *sync.Mutex
	name      string
	limit     int64
	on        func(string, []byte)
	data      []byte
	truncated bool
}

func (s *stream) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.on != nil {
		s.on(s.name, p)
	}
	if s.limit > 0 {
		s.data = append(s.data, p...)
		if int64(len(s.data)) > s.limit {
			s.truncated = true
			if int64(len(s.data)) >= 2*s.limit {
				s.data = append(s.data[:0], s.data[int64(len(s.data))-s.limit:]...)
			}
		}
	}
	return len(p), nil
}

// tail вызывается после Wait, когда копирование завершено.
func (s *stream) tail() ([]byte, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.limit <= 0 {
		return nil, false
	}
	data := s.data
	if int64(len(data)) > s.limit {
		data = data[int64(len(data))-s.limit:]
	}
	return append([]byte(nil), data...), s.truncated
}
