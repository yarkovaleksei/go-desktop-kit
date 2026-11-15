package wailsx

import (
	"log/slog"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/yarkovaleksei/go-desktop-kit/windowstate"
)

// RestoreWindow подставляет в параметры окна o сохранённые в path размер,
// положение и развёрнутость. Вызывается до создания окна. Границы
// подставляются, только если windowstate.Usable принял их для текущих
// экранов и минимума o.MinWidth×o.MinHeight; иначе остаются умолчания o.
// Развёрнутое окно разворачивается и тогда, когда границы не подошли.
func RestoreWindow(a *application.App, o *application.WebviewWindowOptions, path string) {
	st, ok := windowstate.Load(path)
	if !ok {
		return
	}
	var screens []*application.Screen
	if a != nil {
		screens = a.Screen.GetAll()
	}
	applyWindowState(o, st, screens)
}

// applyWindowState подставляет состояние st в o и сообщает, подставлены ли
// границы. Положение задаётся экраном и смещением от его рабочей области:
// так Wails ставит окно одинаково на Linux и Windows.
func applyWindowState(o *application.WebviewWindowOptions, st windowstate.State, screens []*application.Screen) bool {
	areas := make([]windowstate.Rect, 0, len(screens))
	for _, s := range screens {
		if s != nil {
			areas = append(areas, fromRect(s.WorkArea))
		}
	}
	if len(areas) != len(screens) {
		return false // экран nil — список экранов недостоверен
	}
	usable, ok := windowstate.Usable(st, areas, windowstate.Rect{Width: o.MinWidth, Height: o.MinHeight})
	if usable.Maximised {
		o.StartState = application.WindowStateMaximised
	}
	if !ok {
		return false
	}
	i := screenOf(usable.Bounds, areas)
	if i < 0 {
		return false
	}
	b := usable.Bounds
	o.Width, o.Height = b.Width, b.Height
	o.InitialPosition = application.WindowXY
	o.Screen = screens[i]
	o.X, o.Y = b.X-areas[i].X, b.Y-areas[i].Y
	return true
}

// screenOf — экран, на котором лежит больше всего окна b; -1, если окно
// не пересекается ни с одним.
func screenOf(b windowstate.Rect, areas []windowstate.Rect) int {
	best, bestArea := -1, 0
	for i, a := range areas {
		w := min(b.X+b.Width, a.X+a.Width) - max(b.X, a.X)
		h := min(b.Y+b.Height, a.Y+a.Height) - max(b.Y, a.Y)
		if w > 0 && h > 0 && w*h > bestArea {
			best, bestArea = i, w*h
		}
	}
	return best
}

// TrackWindow запоминает обычные границы и развёрнутость окна w и записывает
// их в path, когда окно закрывается или прячется и когда приложение
// завершается. Свёрнутое и полноэкранное окно границ не меняет, у
// развёрнутого сохраняются границы до разворота.
//
// Вызывать до SetupTray. Границы перечитываются в хуке закрытия, а хуки Wails
// выполняются по порядку до первого отменившего: хук трея, прячущий окно,
// должен идти после. Положение перечитывается и при выходе, пока окно видно:
// на Linux (GTK 4) событие перемещения окна не приходит.
func TrackWindow(w *application.WebviewWindow, path string) {
	t := &windowTracker{path: path}
	observe := func() {
		t.observe(w.IsMinimised(), w.IsFullscreen(), w.IsMaximised(), fromRect(w.Bounds()))
	}
	for _, ev := range []events.WindowEventType{
		events.Common.WindowShow,
		events.Common.WindowDidMove,
		events.Common.WindowDidResize,
		events.Common.WindowMaximise,
		events.Common.WindowUnMaximise,
	} {
		w.OnWindowEvent(ev, func(*application.WindowEvent) { observe() })
	}
	w.RegisterHook(events.Common.WindowClosing, func(*application.WindowEvent) {
		observe()
		t.save()
	})
	// Спрятанное окно читать нельзя: его границы уже недостоверны.
	w.OnWindowEvent(events.Common.WindowHide, func(*application.WindowEvent) { t.save() })
	if a := application.Get(); a != nil {
		a.OnShutdown(func() {
			if w.IsVisible() {
				observe()
			}
			t.save()
		})
	}
}

// windowTracker хранит последнее известное состояние окна и пишет его в
// файл, только когда оно изменилось.
type windowTracker struct {
	path string

	mu    sync.Mutex
	st    windowstate.State // пустые границы — обычное окно ещё не видели
	saved windowstate.State
	wrote bool
}

func (t *windowTracker) observe(minimised, fullscreen, maximised bool, b windowstate.Rect) {
	if minimised || fullscreen {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.st.Maximised = maximised
	if !maximised && b.Width > 0 && b.Height > 0 {
		t.st.Bounds = b
	}
}

func (t *windowTracker) save() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.st.Bounds == (windowstate.Rect{}) || (t.wrote && t.st == t.saved) {
		return
	}
	if err := windowstate.Save(t.path, t.st); err != nil {
		slog.Warn("состояние окна не сохранено", "path", t.path, "error", err)
		return
	}
	t.saved, t.wrote = t.st, true
}

func fromRect(r application.Rect) windowstate.Rect {
	return windowstate.Rect{X: r.X, Y: r.Y, Width: r.Width, Height: r.Height}
}
