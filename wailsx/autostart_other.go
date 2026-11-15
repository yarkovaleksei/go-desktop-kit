//go:build !linux

package wailsx

import (
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/yarkovaleksei/go-desktop-kit/autostart"
)

// platformAutostart на Windows и macOS — менеджер Wails: ключ Run в реестре,
// SMAppService или LaunchAgent. Имя записи Wails выводит сам (имя приложения
// или идентификатор пакета macOS): IsEnabled и Disable знают только его,
// поэтому своё имя не задаётся.
func platformAutostart(a *application.App, e autostart.Entry) autostart.Manager {
	return wailsAutostart{m: a.Autostart, args: e.Args}
}

type wailsAutostart struct {
	m    *application.AutostartManager
	args []string
}

func (w wailsAutostart) Enabled() (bool, error) { return w.m.IsEnabled() }

func (w wailsAutostart) SetEnabled(on bool) error {
	if on {
		return w.m.EnableWithOptions(application.AutostartOptions{Arguments: w.args})
	}
	return w.m.Disable()
}
