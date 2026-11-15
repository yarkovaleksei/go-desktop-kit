package wailsx

import (
	"slices"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/yarkovaleksei/go-desktop-kit/autostart"
)

// Autostart — включение запуска при входе в систему. На Linux — файл XDG
// (пакет autostart): Wails записал бы в Exec путь os.Executable, а у AppImage
// это точка монтирования, которая меняется при каждом запуске. На Windows и
// macOS — менеджер автозапуска Wails. Аргументы e.Args дополняются HiddenFlag:
// при входе в систему приложение стартует в трей.
func Autostart(a *application.App, e autostart.Entry) autostart.Manager {
	e.Args = withHiddenFlag(e.Args)
	return platformAutostart(a, e)
}

func withHiddenFlag(args []string) []string {
	if slices.Contains(args, HiddenFlag) {
		return slices.Clone(args)
	}
	return append(slices.Clone(args), HiddenFlag)
}

// errManager — автозапуск, который не удалось подготовить: обе операции
// возвращают причину.
type errManager struct{ err error }

func (m errManager) Enabled() (bool, error) { return false, m.err }
func (m errManager) SetEnabled(bool) error  { return m.err }
