package procrun

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// helperEnv выбирает режим TestHelperProcess в дочернем экземпляре тестового
// бинарника. Так тесты не зависят от sh и sleep и одинаково собираются на всех ОС.
const helperEnv = "GO_DESKTOP_KIT_PROCRUN_HELPER"

// helper возвращает команду, запускающую этот тестовый бинарник в режиме mode.
func helper(mode string, args ...string) Command {
	return Command{
		Path: os.Args[0],
		Args: append([]string{"-test.run=^TestHelperProcess$", "--"}, args...),
		Env:  append(os.Environ(), helperEnv+"="+mode),
	}
}

// TestHelperProcess — не тест, а дочерняя программа для остальных тестов.
func TestHelperProcess(t *testing.T) {
	mode := os.Getenv(helperEnv)
	if mode == "" {
		t.Skip("только дочерний процесс")
	}
	args := os.Args
	for i, a := range args {
		if a == "--" {
			args = args[i+1:]
			break
		}
	}
	switch mode {
	case "exit":
		fmt.Fprint(os.Stdout, "вывод")
		fmt.Fprint(os.Stderr, "причина сбоя")
		os.Exit(7)
	case "both":
		fmt.Fprint(os.Stdout, "раз")
		fmt.Fprint(os.Stderr, "два")
		os.Exit(0)
	case "stdin":
		data, _ := io.ReadAll(os.Stdin)
		os.Stdout.Write(bytes.ToUpper(data))
		os.Exit(0)
	case "noise":
		chunk := bytes.Repeat([]byte("0123456789"), 1000)
		for range 100 {
			os.Stdout.Write(chunk)
		}
		os.Stdout.WriteString("КОНЕЦ")
		os.Exit(0)
	case "hang":
		time.Sleep(time.Minute)
		os.Exit(0)
	case "pid":
		// Сообщает свой pid и ждёт: так тест находит программу после гибели родителя.
		fmt.Fprintf(os.Stdout, "%d\n", os.Getpid())
		time.Sleep(time.Minute)
		os.Exit(0)
	case "orphan-parent":
		// Родитель запускает программу через Exec, как приложение, и пересылает её pid.
		child := helper("pid")
		child.OnOutput = func(stream string, chunk []byte) {
			if stream == Stdout {
				os.Stdout.Write(chunk)
			}
		}
		Exec{}.Run(context.Background(), child)
		os.Exit(0)
	case "spawn":
		// Потомок помощника: KillTree должен завершить и его.
		child := startChild(helper("hang"))
		if err := child.Start(); err != nil {
			fmt.Fprint(os.Stderr, err)
			os.Exit(3)
		}
		fmt.Fprintf(os.Stdout, "%d\n", child.Process.Pid)
		time.Sleep(time.Minute)
		os.Exit(0)
	case "spawn-parent":
		// Родитель запускает программу через Spawn, пересылает её pid и ждёт.
		pids := make(chan int, 1)
		child := helper("pid")
		child.OnOutput = readPid(pids)
		Spawn(context.Background(), child, 50*time.Millisecond)
		fmt.Fprintf(os.Stdout, "%d\n", <-pids)
		time.Sleep(time.Minute)
		os.Exit(0)
	case "touch":
		// Ждёт немного, чтобы пережить отпустившего его родителя, и создаёт файл.
		time.Sleep(100 * time.Millisecond)
		os.WriteFile(args[0], []byte("ok"), 0o600)
		os.Exit(0)
	}
	os.Exit(2)
}

func TestRun(t *testing.T) {
	tests := []struct {
		name  string
		cmd   func() Command
		check func(t *testing.T, res Result, err error)
	}{
		{
			name: "ненулевой код — не ошибка, оба потока захвачены",
			cmd: func() Command {
				c := helper("exit")
				c.StdoutLimit, c.StderrLimit = 1024, 1024
				return c
			},
			check: func(t *testing.T, res Result, err error) {
				if err != nil || res.Code != 7 {
					t.Fatalf("ожидался код 7 без ошибки: %v %+v", err, res)
				}
				if string(res.Stdout) != "вывод" || string(res.Stderr) != "причина сбоя" {
					t.Fatalf("неверный захват: %q %q", res.Stdout, res.Stderr)
				}
			},
		},
		{
			name: "без лимита поток не захватывается",
			cmd:  func() Command { return helper("both") },
			check: func(t *testing.T, res Result, err error) {
				if err != nil || res.Code != 0 || res.Stdout != nil || res.Stderr != nil {
					t.Fatalf("%v %+v", err, res)
				}
			},
		},
		{
			name: "stdin передаётся программе",
			cmd: func() Command {
				c := helper("stdin")
				c.Stdin = strings.NewReader("abc")
				c.StdoutLimit = 16
				return c
			},
			check: func(t *testing.T, res Result, err error) {
				if err != nil || string(res.Stdout) != "ABC" {
					t.Fatalf("%v %q", err, res.Stdout)
				}
			},
		},
		{
			name: "вывод обрезается по лимиту, сохраняется хвост",
			cmd: func() Command {
				c := helper("noise")
				c.StdoutLimit = 100
				return c
			},
			check: func(t *testing.T, res Result, err error) {
				if err != nil || !res.StdoutTruncated || len(res.Stdout) != 100 || !bytes.HasSuffix(res.Stdout, []byte("КОНЕЦ")) {
					t.Fatalf("%v truncated=%v len=%d", err, res.StdoutTruncated, len(res.Stdout))
				}
				if res.StderrTruncated {
					t.Fatal("stderr не должен быть обрезан")
				}
			},
		},
		{
			name: "собственный таймаут — ErrTimeout, а не отмена",
			cmd: func() Command {
				c := helper("hang")
				c.Timeout = 200 * time.Millisecond
				return c
			},
			check: func(t *testing.T, res Result, err error) {
				if !errors.Is(err, ErrTimeout) || errors.Is(err, ErrCanceled) || res.Code != -1 {
					t.Fatalf("%v %+v", err, res)
				}
			},
		},
		{
			name: "нет программы — ошибка запуска",
			cmd: func() Command {
				return Command{Path: filepath.Join(t.TempDir(), "нет-такой-программы")}
			},
			check: func(t *testing.T, res Result, err error) {
				if err == nil || errors.Is(err, ErrCanceled) || res.Code != -1 {
					t.Fatalf("%v %+v", err, res)
				}
			},
		},
		{
			name: "голое имя без файла в PATH — exec.ErrNotFound",
			cmd:  func() Command { return Command{Path: "go-desktop-kit-нет-такой-программы"} },
			check: func(t *testing.T, _ Result, err error) {
				if !errors.Is(err, exec.ErrNotFound) {
					t.Fatal(err)
				}
			},
		},
		{
			name: "пустой путь — ошибка",
			cmd:  func() Command { return Command{} },
			check: func(t *testing.T, _ Result, err error) {
				if err == nil {
					t.Fatal("ожидалась ошибка")
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			started := time.Now()
			res, err := Exec{}.Run(context.Background(), tt.cmd())
			if time.Since(started) > 10*time.Second {
				t.Fatalf("Run шёл %s", time.Since(started))
			}
			tt.check(t, res, err)
		})
	}
}

// TestRunOnOutput проверяет потоковую передачу с именем потока.
func TestRunOnOutput(t *testing.T) {
	got := map[string]*strings.Builder{Stdout: {}, Stderr: {}}
	c := helper("both")
	c.OnOutput = func(stream string, chunk []byte) { got[stream].Write(chunk) }
	if _, err := (Exec{}).Run(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	if got[Stdout].String() != "раз" || got[Stderr].String() != "два" {
		t.Fatalf("%q %q", got[Stdout], got[Stderr])
	}
}

// TestRunCanceledBeforeStart не запускает программу при уже отменённом context.
func TestRunCanceledBeforeStart(t *testing.T) {
	ctx, cancel := context.WithCancelCause(context.Background())
	cause := errors.New("пользователь отменил")
	cancel(cause)
	_, err := Exec{}.Run(ctx, helper("exit"))
	if !errors.Is(err, ErrCanceled) || !errors.Is(err, cause) {
		t.Fatal(err)
	}
}

// readPid собирает строку с pid из OnOutput и отправляет его в канал.
func readPid(pids chan<- int) func(string, []byte) {
	var line strings.Builder
	return func(stream string, chunk []byte) {
		if stream != Stdout {
			return
		}
		line.Write(chunk)
		if text := line.String(); strings.HasSuffix(text, "\n") {
			if pid, err := strconv.Atoi(strings.TrimSpace(text)); err == nil {
				pids <- pid
			}
		}
	}
}

// waitGone ждёт завершения процесса pid; по истечении срока убирает его и валит тест.
func waitGone(t *testing.T, pid int, within time.Duration, what string) {
	t.Helper()
	deadline := time.Now().Add(within)
	for !processGone(pid) {
		if time.Now().After(deadline) {
			killPid(pid)
			t.Fatalf("процесс %d пережил %s", pid, what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestRunCancelKillsDescendants проверяет главное свойство отмены: потомок
// программы тоже завершается и не продолжает работу после отменённого задания.
func TestRunCancelKillsDescendants(t *testing.T) {
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	pids := make(chan int, 1)
	c := helper("spawn")
	c.OnOutput = readPid(pids)
	done := make(chan error, 1)
	go func() {
		_, err := Exec{}.Run(ctx, c)
		done <- err
	}()
	var child int
	select {
	case child = <-pids:
	case <-time.After(10 * time.Second):
		t.Fatal("помощник не сообщил pid потомка")
	}
	if processGone(child) {
		t.Fatal("потомок завершился до отмены")
	}
	reason := errors.New("отмена теста")
	cancel(reason)
	select {
	case err := <-done:
		if !errors.Is(err, ErrCanceled) || !errors.Is(err, reason) {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run не завершился после отмены")
	}
	waitGone(t, child, 5*time.Second, "отмену")
}

// TestKillTreeDone: нечего завершать — os.ErrProcessDone.
func TestKillTreeDone(t *testing.T) {
	if err := KillTree(nil); !errors.Is(err, os.ErrProcessDone) {
		t.Fatal(err)
	}
}

// TestStartDetached: отпущенная программа продолжает работу после возврата.
func TestStartDetached(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "marker")
	h := helper("touch", marker)
	cmd := exec.Command(h.Path, h.Args...)
	cmd.Env = h.Env
	if err := StartDetached(cmd); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(marker); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("отпущенная программа не создала файл")
		}
		time.Sleep(20 * time.Millisecond)
	}
}
