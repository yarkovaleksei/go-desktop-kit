package wailsx

import (
	"log/slog"
	"runtime"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/yarkovaleksei/go-desktop-kit/windowstate"
)

// RestoreWindow подставляет в параметры окна o сохранённые в path размер,
// положение и развёрнутость. Вызывается до создания окна. Границы
// подставляются, только если windowstate.Usable принял их для текущих
// экранов и минимума o.MinWidth×o.MinHeight; иначе остаются умолчания o.
// Развёрнутое окно разворачивается и тогда, когда границы не подошли.
//
// То, что до запуска применить нельзя, RestoreWindow оставляет TrackWindow с
// тем же path: на Linux (GTK 4) до App.Run экранов нет, а Width, Height и
// StartState окна применяются непостоянно, поэтому размер, положение и
// разворот ставятся ещё раз, когда окно готово (lateApply).
func RestoreWindow(a *application.App, o *application.WebviewWindowOptions, path string) {
	st, ok := windowstate.Load(path)
	p := lateWindow{
		state: st, saved: ok,
		width: o.Width, height: o.Height, minWidth: o.MinWidth, minHeight: o.MinHeight,
	}
	if ok {
		var screens []*application.Screen
		if a != nil {
			screens = a.Screen.GetAll()
		}
		p.applied = applyWindowState(o, st, screens)
	}
	late.Store(path, p)
}

// late — что RestoreWindow оставил для TrackWindow, по пути файла состояния.
var late sync.Map

// lateWindow — сохранённое состояние и умолчания окна для lateApply.
type lateWindow struct {
	state   windowstate.State
	saved   bool // в файле было состояние
	applied bool // RestoreWindow подставил сохранённые границы в параметры окна

	width, height, minWidth, minHeight int
}

// needsLate сообщает, нужно ли ставить размер и положение после показа окна:
// на Linux — всегда (начальный размер GTK 4 применяется через раз), на других
// ОС — если сохранённые границы до запуска подставить не удалось.
func needsLate(goos string, p lateWindow) bool {
	return goos == "linux" || (p.saved && !p.applied)
}

// lateTarget — что поставить окну, когда экраны известны: сохранённые
// абсолютные границы, если они годны для screens, иначе только размер по
// умолчанию; и нужно ли развернуть окно.
func lateTarget(p lateWindow, screens []*application.Screen) (b windowstate.Rect, haveBounds, maximise bool) {
	o := application.WebviewWindowOptions{Width: p.width, Height: p.height, MinWidth: p.minWidth, MinHeight: p.minHeight}
	if p.saved && applyWindowState(&o, p.state, screens) {
		a := o.Screen.WorkArea
		b = windowstate.Rect{X: a.X + o.X, Y: a.Y + o.Y, Width: o.Width, Height: o.Height}
		haveBounds = true
	} else {
		b = windowstate.Rect{Width: p.width, Height: p.height}
	}
	return b, haveBounds, o.StartState == application.WindowStateMaximised
}

// Повторы lateApply: GTK 4 применяет размер, только когда окно устоялось,
// и момент этот заранее не известен. Результат проверяется и при отказе
// ставится снова.
const (
	lateAttempts = 10
	lateDelay    = 200 * time.Millisecond
)

// maxFrameOffset — наибольшая поправка положения за попытку. SetPosition в
// GTK 4 ставит внешний угол окна, а Bounds отдаёт угол содержимого: разница —
// высота заголовка. Большее расхождение — не заголовок, а отказ оконного
// менеджера, и окно за ним не двигается.
const maxFrameOffset = 100

// lateCheck сравнивает фактические границы got с целью b и возвращает, готово
// ли окно, и положение для следующего SetPosition: pos, сдвинутое на
// расхождение, если оно похоже на смещение заголовка.
func lateCheck(b windowstate.Rect, haveBounds bool, pos, got windowstate.Rect) (bool, windowstate.Rect) {
	sizeOK := got.Width == b.Width && got.Height == b.Height
	if !haveBounds {
		return sizeOK, pos
	}
	dx, dy := got.X-b.X, got.Y-b.Y
	if dx == 0 && dy == 0 {
		return sizeOK, pos
	}
	if abs(dx) <= maxFrameOffset && abs(dy) <= maxFrameOffset {
		pos.X -= dx
		pos.Y -= dy
	}
	return false, pos
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// lateApply ставит окну размер и положение из p по уже известным экранам и
// разворачивает его, если оно было развёрнуто. Окно без годных сохранённых
// границ получает размер по умолчанию и встаёт по центру.
//
// Перед разворотом границы закрепляются в t: Wails снимает ограничения
// размера, и до того как окно станет развёрнутым, GTK показывает его с
// размером по умолчанию — эти промежуточные границы запоминать нельзя.
func lateApply(w *application.WebviewWindow, p lateWindow, t *windowTracker) {
	var screens []*application.Screen
	if a := application.Get(); a != nil {
		screens = a.Screen.GetAll()
	}
	b, haveBounds, maximise := lateTarget(p, screens)
	if b.Width > 0 && b.Height > 0 {
		pos := windowstate.Rect{X: b.X, Y: b.Y}
		for i := 0; i < lateAttempts; i++ {
			// GTK меняет размер, только если размер по умолчанию изменился:
			// повтор того же значения ничего не делает, поэтому сначала соседнее.
			w.SetSize(b.Width, b.Height-1)
			w.SetSize(b.Width, b.Height)
			if haveBounds {
				w.SetPosition(pos.X, pos.Y)
			} else {
				w.Center()
			}
			time.Sleep(lateDelay)
			got := fromRect(w.Bounds())
			var ok bool
			ok, pos = lateCheck(b, haveBounds, pos, got)
			if ok {
				break
			}
		}
	}
	if maximise {
		if t != nil && b.Width > 0 && b.Height > 0 && haveBounds {
			t.pin(b, pinTimeout)
		}
		w.Maximise()
	}
}

// pinTimeout — сколько закреплённые границы ждут разворота окна. Если
// оконный менеджер окно так и не развернул, дальше границы снова следуют за
// окном.
const pinTimeout = 2 * time.Second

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
//
// Если для path вызывался RestoreWindow, TrackWindow доводит его работу: на
// Linux ставит размер, положение и разворот, когда окно готово и видно (см.
// RestoreWindow).
func TrackWindow(w *application.WebviewWindow, path string) {
	t := &windowTracker{path: path}
	if v, ok := late.LoadAndDelete(path); ok && needsLate(runtime.GOOS, v.(lateWindow)) {
		trackLate(w, v.(lateWindow), t)
	}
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

// trackLate запускает lateApply один раз: по готовности рантайма окна, если
// окно уже видно, иначе по первому показу (запуск в трей).
func trackLate(w *application.WebviewWindow, p lateWindow, t *windowTracker) {
	var once sync.Once
	apply := func() { once.Do(func() { go lateApply(w, p, t) }) }
	w.OnWindowEvent(events.Common.WindowRuntimeReady, func(*application.WindowEvent) {
		if w.IsVisible() {
			apply()
		}
	})
	w.OnWindowEvent(events.Common.WindowShow, func(*application.WindowEvent) { apply() })
}

// windowTracker хранит последнее известное состояние окна и пишет его в
// файл, только когда оно изменилось.
type windowTracker struct {
	path string

	mu    sync.Mutex
	st    windowstate.State // пустые границы — обычное окно ещё не видели
	saved windowstate.State
	wrote bool
	// pinUntil — до этого времени, пока окно не развёрнуто, наблюдения не
	// меняют st (см. pin). Нулевое — закрепления нет.
	pinUntil time.Time
	now      func() time.Time // nil — time.Now
}

// pin закрепляет обычные границы b на время разворота окна: до первого
// наблюдения развёрнутого окна, но не дольше timeout.
func (t *windowTracker) pin(b windowstate.Rect, timeout time.Duration) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.st.Bounds = b
	t.pinUntil = t.clock().Add(timeout)
}

func (t *windowTracker) clock() time.Time {
	if t.now != nil {
		return t.now()
	}
	return time.Now()
}

func (t *windowTracker) observe(minimised, fullscreen, maximised bool, b windowstate.Rect) {
	if minimised || fullscreen {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.pinUntil.IsZero() {
		if maximised || !t.clock().Before(t.pinUntil) {
			t.pinUntil = time.Time{}
		} else {
			return // промежуточные границы до разворота
		}
	}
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
