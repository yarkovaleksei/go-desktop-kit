package procrun

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// stillActive — код GetExitCodeProcess для работающего процесса (STILL_ACTIVE).
const stillActive = 259

// prepare запрещает программе создавать окно консоли. GUI-подсистема
// приложения на дочерние exe не распространяется: без CREATE_NO_WINDOW каждый
// запуск консольной программы открывал бы окно. CREATE_NEW_CONSOLE с этим
// несовместим и снимается; остальные флаги и поля SysProcAttr сохраняются.
func prepare(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.HideWindow = true
	cmd.SysProcAttr.CreationFlags &^= windows.CREATE_NEW_CONSOLE
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_NO_WINDOW
}

// KillTree завершает процесс вместе с потомками через taskkill /T /F. taskkill
// находит потомков только через живого родителя, поэтому завершённый процесс
// не трогается (os.ErrProcessDone). Пока Go держит handle процесса (до Wait),
// его pid не достанется другой программе. taskkill запускается без окна и не
// дольше 5 секунд; при его сбое завершается сам процесс.
func KillTree(p *os.Process) error {
	if p == nil || p.Pid <= 0 {
		return os.ErrProcessDone
	}
	if alive, known := running(p.Pid); known && !alive {
		return os.ErrProcessDone
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, taskkillPath(), "/pid", strconv.Itoa(p.Pid), "/T", "/F")
	prepare(cmd)
	if err := cmd.Run(); err != nil {
		return p.Kill()
	}
	return nil
}

// running сообщает, работает ли процесс; known=false, если состояние узнать не
// удалось (тогда KillTree всё же пытается завершить дерево).
func running(pid int) (alive, known bool) {
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return false, false
	}
	defer windows.CloseHandle(handle)
	var code uint32
	if err := windows.GetExitCodeProcess(handle, &code); err != nil {
		return false, false
	}
	return code == stillActive, true
}

// taskkillPath берёт системный taskkill из %SystemRoot%\System32, а не из PATH
// или текущего каталога. Голое имя — последний вариант.
func taskkillPath() string {
	if root := os.Getenv("SystemRoot"); root != "" {
		return filepath.Join(root, "System32", "taskkill.exe")
	}
	if dir, err := windows.GetSystemDirectory(); err == nil && dir != "" {
		return filepath.Join(dir, "taskkill.exe")
	}
	return "taskkill.exe"
}

// appJob — объект задания приложения с JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE. Его
// единственный handle не наследуется и не закрывается до выхода: ОС закрывает
// его при любом завершении приложения, в том числе аварийном, и вместе с ним
// завершает все программы задания. При сбое создания handle нулевой, и
// программы запускаются без привязки.
var appJob = sync.OnceValue(func() windows.Handle {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		windows.CloseHandle(job)
		return 0
	}
	return job
})

// start запускает программу и сразу включает её в объект задания приложения:
// её будущие потомки наследуют задание. Потомок, порождённый до включения,
// остался бы вне задания. Сбой включения запуск не отменяет: отмена и таймаут
// по-прежнему завершают дерево через taskkill.
func start(cmd *exec.Cmd) error {
	if err := cmd.Start(); err != nil {
		return err
	}
	if job := appJob(); job != 0 {
		handle, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
		if err == nil {
			_ = windows.AssignProcessToJobObject(job, handle)
			windows.CloseHandle(handle)
		}
	}
	return nil
}

// unbind отделяет программу Spawn от приложения: своя группа процессов, без
// объекта задания (Spawn не вызывает start). CREATE_NO_WINDOW не даёт окна
// консольной программе и не влияет на окна GUI-программ; HideWindow не
// ставится, иначе explorer открылся бы скрытым.
func unbind(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_NEW_PROCESS_GROUP | windows.CREATE_NO_WINDOW
}

// StartDetached запускает программу отдельно от приложения и сразу отпускает
// её. В отличие от Exec окно не скрывается: так запускается установщик
// обновления со своим интерфейсом. Новая группа процессов не получает Ctrl+C
// приложения.
func StartDetached(cmd *exec.Cmd) error {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_NEW_PROCESS_GROUP
	cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, nil, nil
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
