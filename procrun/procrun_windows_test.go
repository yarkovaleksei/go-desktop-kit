package procrun

import (
	"context"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// consoleProbeEnv включает TestConsoleChild в дочернем процессе.
const consoleProbeEnv = "GO_DESKTOP_KIT_PROCRUN_CONSOLE_PROBE"

// startChild собирает exec.Cmd для потомка помощника; taskkill /T найдёт его
// через живого родителя.
func startChild(c Command) *exec.Cmd {
	cmd := exec.Command(c.Path, c.Args...)
	cmd.Env = c.Env
	prepare(cmd)
	return cmd
}

// processGone — процесс завершился или его состояние узнать нельзя (его нет).
func processGone(pid int) bool {
	alive, known := running(pid)
	return !known || !alive
}

// killPid убирает процесс, если тест не прошёл.
func killPid(pid int) {
	if p, err := os.FindProcess(pid); err == nil {
		p.Kill()
	}
}

// TestPrepareKeepsFlags: окно консоли скрывается, CREATE_NEW_CONSOLE снимается,
// прочие флаги сохраняются.
func TestPrepareKeepsFlags(t *testing.T) {
	cmd := exec.Command("program.exe")
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.CREATE_NEW_CONSOLE}
	prepare(cmd)
	f := cmd.SysProcAttr.CreationFlags
	if !cmd.SysProcAttr.HideWindow || f&windows.CREATE_NO_WINDOW == 0 || f&windows.CREATE_NEW_CONSOLE != 0 || f&windows.CREATE_NEW_PROCESS_GROUP == 0 {
		t.Fatalf("%+v", cmd.SysProcAttr)
	}
}

// TestRunNoConsole запускает тестовый exe консольной подсистемы: у него должен
// работать stdout и не должно быть окна консоли.
func TestRunNoConsole(t *testing.T) {
	c := Command{
		Path:        os.Args[0],
		Args:        []string{"-test.run=^TestConsoleChild$", "-test.v"},
		Env:         append(os.Environ(), consoleProbeEnv+"=1"),
		Timeout:     10 * time.Second,
		StdoutLimit: 64 * 1024,
	}
	res, err := Exec{}.Run(context.Background(), c)
	if err != nil || res.Code != 0 {
		t.Fatalf("%v, код %d; stdout: %s", err, res.Code, res.Stdout)
	}
}

// TestConsoleChild проверяет реальное состояние Win32, а не только флаги exec.Cmd.
func TestConsoleChild(t *testing.T) {
	if os.Getenv(consoleProbeEnv) != "1" {
		t.Skip("только дочерняя проверка")
	}
	window, _, _ := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetConsoleWindow").Call()
	if window != 0 {
		t.Fatalf("программа получила окно консоли: %#x", window)
	}
}

// TestTaskkillPath: taskkill берётся из системного каталога, а не из PATH.
func TestTaskkillPath(t *testing.T) {
	t.Setenv("SystemRoot", `C:\Windows`)
	if path := taskkillPath(); path != `C:\Windows\System32\taskkill.exe` {
		t.Fatal(path)
	}
}
