package procrun

import (
	"os/exec"
	"runtime"
	"syscall"
)

// bindToParent просит ядро убить программу SIGKILL, когда умирает приложение
// (PR_SET_PDEATHSIG): после аварийного завершения программа не остаётся
// работать сиротой. Гонку «родитель умер до prctl» Go проверяет сам. Сигнал
// получает только прямой потомок; его потомки обычно завершаются по закрытым pipes.
func bindToParent(attr *syscall.SysProcAttr) {
	attr.Pdeathsig = syscall.SIGKILL
}

// spawner выполняет запуски на одном навсегда закреплённом потоке ОС. Ядро
// посылает Pdeathsig, когда завершается поток-родитель, а не процесс: поток,
// который Go освободил бы после LockOSThread без Unlock, убил бы работающую
// программу. Этот поток живёт до выхода приложения.
var spawner = make(chan func())

func init() {
	go func() {
		runtime.LockOSThread()
		for start := range spawner {
			start()
		}
	}()
}

// start запускает программу на потоке spawner. Запуски идут по одному: fork и
// exec занимают доли миллисекунды, ожидание программы идёт в вызывающей горутине.
func start(cmd *exec.Cmd) error {
	done := make(chan error, 1)
	spawner <- func() { done <- cmd.Start() }
	return <-done
}
