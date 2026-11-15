package wailsx

import (
	"os"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/yarkovaleksei/go-desktop-kit/autostart"
)

// platformAutostart на Linux пишет файл XDG в каталог настроек пользователя.
// Пустой e.Exec — путь этой сборки с учётом APPIMAGE.
func platformAutostart(_ *application.App, e autostart.Entry) autostart.Manager {
	if e.Exec == "" {
		exe, err := autostart.Executable(os.Getenv("APPIMAGE"))
		if err != nil {
			return errManager{err}
		}
		e.Exec = exe
	}
	dir, err := os.UserConfigDir() // учитывает XDG_CONFIG_HOME
	if err != nil {
		return errManager{err}
	}
	return autostart.XDG(dir, e)
}
