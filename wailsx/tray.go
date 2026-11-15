package wailsx

import (
	"runtime"
	"slices"
	"sync/atomic"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

// HiddenFlag — аргумент запуска без окна, сразу в трей. С ним приложение
// запускает автозапуск (Autostart).
const HiddenFlag = "--hidden"

// TrayItem — пункт меню трея. Пустой Label — разделитель.
type TrayItem struct {
	Label   string
	OnClick func()
}

// TrayOptions — значок, подсказка и меню трея.
type TrayOptions struct {
	Icon []byte
	// TemplateIcon — шаблонное изображение для строки меню macOS: система
	// перекрашивает его под светлую и тёмную тему. Пусто — Icon.
	TemplateIcon []byte
	Tooltip      string
	// Items строит меню; вызывается в SetupTray и при каждом Refresh, поэтому
	// подписи можно брать из текущего языка.
	Items func() []TrayItem
	// HideOnClose спрашивается при каждом закрытии окна: true — окно прячется
	// в трей, false или nil — приложение завершается.
	HideOnClose func() bool
}

// Tray — значок приложения в трее. Без трея в системе значка нет, и методы
// ничего не делают.
type Tray struct {
	tray  *application.SystemTray
	items func() []TrayItem
}

// TrayAvailable сообщает, есть ли в системе трей. На Linux — есть ли в сессии
// хост значков StatusNotifierItem (в KDE он встроен, в GNOME появляется с
// расширением AppIndicator); в Windows и macOS трей есть всегда.
func TrayAvailable() bool { return trayAvailable() }

// SetupTray добавляет значок в трей и перехватывает закрытие окна w: если
// o.HideOnClose вернёт true, окно прячется, а приложение продолжает работать.
// Возвращённая quit завершает приложение в обход перехвата — её зовёт пункт
// «Выйти». Без трея значок не создаётся и закрытие окна всегда завершает
// приложение: иначе до спрятанного окна было бы не добраться.
//
// TrackWindow вызывается раньше SetupTray: хук трея отменяет закрытие, и
// хуки, добавленные после него, при прятанье окна не выполняются.
func SetupTray(a *application.App, w *application.WebviewWindow, o TrayOptions) (tray *Tray, quit func()) {
	var quitting atomic.Bool
	quit = func() {
		quitting.Store(true)
		a.Quit()
	}
	tray = &Tray{items: o.Items}
	if !TrayAvailable() {
		return tray, quit
	}

	tray.tray = a.SystemTray.New()
	if runtime.GOOS == "darwin" && len(o.TemplateIcon) > 0 {
		tray.tray.SetTemplateIcon(o.TemplateIcon)
	} else if len(o.Icon) > 0 {
		tray.tray.SetIcon(o.Icon)
	}
	if o.Tooltip != "" {
		tray.tray.SetTooltip(o.Tooltip)
	}
	tray.tray.OnClick(func() { showWindow(w) })
	tray.Refresh()

	w.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		if hideOnClose(true, quitting.Load(), o.HideOnClose) {
			e.Cancel()
			w.Hide()
		}
	})
	return tray, quit
}

// Refresh перестраивает меню трея по Items, например после смены языка.
func (t *Tray) Refresh() {
	if t == nil || t.tray == nil {
		return
	}
	menu := application.NewMenu()
	if t.items != nil {
		for _, it := range t.items() {
			if it.Label == "" {
				menu.AddSeparator()
				continue
			}
			item := menu.Add(it.Label)
			if click := it.OnClick; click != nil {
				item.OnClick(func(*application.Context) { click() })
			}
		}
	}
	t.tray.SetMenu(menu)
}

// hideOnClose решает, спрятать ли окно вместо закрытия: только при видимом
// значке, не во время выхода и если так просит настройка.
func hideOnClose(trayShown, quitting bool, setting func() bool) bool {
	return trayShown && !quitting && setting != nil && setting()
}

// StartHidden сообщает, что окно не нужно показывать при запуске: в args есть
// HiddenFlag, работа в фоне включена и трей доступен. Иначе окно
// показывается — без трея до приложения было бы не добраться.
func StartHidden(args []string, background bool) bool {
	return startHidden(args, background, TrayAvailable)
}

func startHidden(args []string, background bool, trayAvailable func() bool) bool {
	return background && slices.Contains(args, HiddenFlag) && trayAvailable()
}

func showWindow(w *application.WebviewWindow) {
	w.Show()
	w.Focus()
}
