package procrun

import (
	"bufio"
	"context"
	"errors"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestSpawn(t *testing.T) {
	exit := helper("exit")
	exit.StderrLimit = 1024
	tests := []struct {
		name    string
		cmd     Command
		wait    time.Duration
		running bool
		code    int
		stderr  string
		err     error
	}{
		{
			name:   "завершилась за wait с ненулевым кодом — не ошибка",
			cmd:    exit,
			wait:   10 * time.Second,
			code:   7,
			stderr: "причина сбоя",
		},
		{
			name:    "ещё работает — running, без ошибки",
			cmd:     helper("pid"),
			wait:    300 * time.Millisecond,
			running: true,
			code:    -1,
		},
		{
			name: "нет программы — ошибка запуска",
			cmd:  Command{Path: "go-desktop-kit-нет-такой-программы"},
			wait: time.Second,
			code: -1,
			err:  exec.ErrNotFound,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pids := make(chan int, 1)
			c := tt.cmd
			c.OnOutput = readPid(pids)
			res, running, err := Spawn(context.Background(), c, tt.wait)
			if running {
				// Программа продолжает работу и после теста: убрать её.
				select {
				case pid := <-pids:
					defer killPid(pid)
				case <-time.After(10 * time.Second):
					t.Error("программа не сообщила pid")
				}
			}
			if (tt.err == nil) != (err == nil) || tt.err != nil && !errors.Is(err, tt.err) {
				t.Fatalf("ошибка %v, ожидалась %v", err, tt.err)
			}
			if running != tt.running || res.Code != tt.code || string(res.Stderr) != tt.stderr {
				t.Fatalf("running=%v %+v", running, res)
			}
		})
	}
}

// TestSpawnCancelKeepsProgram: отмена прерывает ожидание, но не программу.
func TestSpawnCancelKeepsProgram(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	pids := make(chan int, 1)
	c := helper("pid")
	c.OnOutput = readPid(pids)
	got := make(chan int, 1)
	go func() {
		pid := <-pids
		got <- pid
		cancel()
	}()
	_, running, err := Spawn(ctx, c, time.Minute)
	if !errors.Is(err, ErrCanceled) || !running {
		t.Fatalf("running=%v %v", running, err)
	}
	pid := <-got
	defer killPid(pid)
	time.Sleep(200 * time.Millisecond)
	if processGone(pid) {
		t.Fatal("отмена ожидания остановила программу")
	}
}

// TestSpawnSurvivesKilledParent: программа Spawn не привязана к приложению и
// переживает его аварийное завершение — в отличие от программы Exec
// (TestChildDiesWithKilledParent).
func TestSpawnSurvivesKilledParent(t *testing.T) {
	parent := startChild(helper("spawn-parent"))
	stdout, err := parent.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := parent.Start(); err != nil {
		t.Fatal(err)
	}
	defer parent.Wait()
	lines := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(stdout).ReadString('\n')
		lines <- line
	}()
	var child int
	select {
	case line := <-lines:
		child, err = strconv.Atoi(strings.TrimSpace(line))
		if err != nil {
			parent.Process.Kill()
			t.Fatalf("pid программы: %q", line)
		}
	case <-time.After(10 * time.Second):
		parent.Process.Kill()
		t.Fatal("родитель не сообщил pid программы")
	}
	defer killPid(child)
	if err := parent.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	if processGone(child) {
		t.Fatal("программа Spawn завершилась вместе с родителем")
	}
}
