//go:build unix

package procrun

import (
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// startChild собирает exec.Cmd без prepare: потомок остаётся в группе
// родителя-помощника, и KillTree группы должен завершить и его.
func startChild(c Command) *exec.Cmd {
	cmd := exec.Command(c.Path, c.Args...)
	cmd.Env = c.Env
	return cmd
}

// processGone считает завершённым и зомби: нового родителя-сборщика может не быть.
func processGone(pid int) bool {
	if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
		return true
	}
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		// Без /proc (macOS) достаточно kill(pid, 0); зомби там считается живым.
		return false
	}
	text := string(data)
	fields := strings.Fields(text[strings.LastIndexByte(text, ')')+1:])
	return len(fields) > 0 && fields[0] == "Z"
}

// killPid убирает процесс, если тест не прошёл.
func killPid(pid int) { syscall.Kill(pid, syscall.SIGKILL) }

// TestPrepareKeepsAttrs: prepare делает группу и не теряет прочие поля SysProcAttr.
func TestPrepareKeepsAttrs(t *testing.T) {
	cmd := exec.Command("true")
	cmd.SysProcAttr = &syscall.SysProcAttr{Noctty: true}
	prepare(cmd)
	if !cmd.SysProcAttr.Setpgid || cmd.SysProcAttr.Pgid != 0 || !cmd.SysProcAttr.Noctty {
		t.Fatalf("%+v", cmd.SysProcAttr)
	}
}
