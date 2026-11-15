//go:build unix && !linux

package procrun

import (
	"os/exec"
	"syscall"
)

// bindToParent: в Unix без PR_SET_PDEATHSIG (macOS, BSD) привязки к жизни
// приложения нет; отмену и таймаут по-прежнему обеспечивает группа процессов.
func bindToParent(*syscall.SysProcAttr) {}

// start запускает программу обычным образом.
func start(cmd *exec.Cmd) error { return cmd.Start() }
