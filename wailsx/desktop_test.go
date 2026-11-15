package wailsx

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/yarkovaleksei/go-desktop-kit/autostart"
	"github.com/yarkovaleksei/go-desktop-kit/windowstate"
)

// Без трея закрытие всегда завершает приложение; с треем окно прячется,
// только если так просит настройка и приложение не выходит.
func TestHideOnClose(t *testing.T) {
	yes := func() bool { return true }
	no := func() bool { return false }
	for _, tt := range []struct {
		name     string
		tray     bool
		quitting bool
		setting  func() bool
		wantHide bool
	}{
		{"без трея, фон включён", false, false, yes, false},
		{"без трея, фон выключен", false, false, no, false},
		{"трей, фон включён", true, false, yes, true},
		{"трей, фон выключен", true, false, no, false},
		{"трей, настройки нет", true, false, nil, false},
		{"трей, идёт выход", true, true, yes, false},
	} {
		if got := hideOnClose(tt.tray, tt.quitting, tt.setting); got != tt.wantHide {
			t.Errorf("%s: %v, want %v", tt.name, got, tt.wantHide)
		}
	}
}

// Окно не показывается при запуске только при флаге, включённом фоне и
// доступном трее.
func TestStartHidden(t *testing.T) {
	tray := func() bool { return true }
	noTray := func() bool { return false }
	for _, tt := range []struct {
		args       []string
		background bool
		tray       func() bool
		want       bool
	}{
		{[]string{HiddenFlag}, true, tray, true},
		{[]string{"--other", HiddenFlag}, true, tray, true},
		{[]string{HiddenFlag}, false, tray, false},
		{[]string{HiddenFlag}, true, noTray, false},
		{nil, true, tray, false},
		{[]string{"--hidden=1"}, true, tray, false},
	} {
		if got := startHidden(tt.args, tt.background, tt.tray); got != tt.want {
			t.Errorf("startHidden(%q, %v, трей %v) = %v, want %v", tt.args, tt.background, tt.tray(), got, tt.want)
		}
	}
	if StartHidden(nil, true) {
		t.Error("StartHidden без флага")
	}
}

// Идентификатор стабилен для одного каталога настроек, различается для
// разных и начинается с идентификатора продукта.
func TestInstanceID(t *testing.T) {
	a := instanceID("io.github.owner.demo", "/home/u/.config/demo")
	if a != instanceID("io.github.owner.demo", "/home/u/.config/demo") {
		t.Error("идентификатор нестабилен")
	}
	if a != instanceID("io.github.owner.demo", "/home/u/.config/demo/") {
		t.Error("завершающая косая черта меняет идентификатор")
	}
	if a == instanceID("io.github.owner.demo", "/tmp/demo-dev") {
		t.Error("разные каталоги дают один идентификатор")
	}
	if a == instanceID("io.github.owner.other", "/home/u/.config/demo") {
		t.Error("разные продукты дают один идентификатор")
	}
	if !strings.HasPrefix(a, "io.github.owner.demo.c") || len(a) != len("io.github.owner.demo.c")+12 {
		t.Errorf("вид идентификатора: %q", a)
	}
}

// Повторный запуск без HiddenFlag зовёт onSecond с его аргументами, с флагом —
// не зовёт.
func TestSingleInstance(t *testing.T) {
	var got [][]string
	o := SingleInstance("io.github.owner.demo", "/cfg", func(args []string) { got = append(got, args) })
	if o.UniqueID != instanceID("io.github.owner.demo", "/cfg") {
		t.Errorf("UniqueID: %q", o.UniqueID)
	}
	o.OnSecondInstanceLaunch(application.SecondInstanceData{Args: []string{"/usr/bin/demo"}})
	o.OnSecondInstanceLaunch(application.SecondInstanceData{Args: []string{"/usr/bin/demo", HiddenFlag}})
	if len(got) != 1 || !slices.Equal(got[0], []string{"/usr/bin/demo"}) {
		t.Errorf("вызовы onSecond: %q", got)
	}
	SingleInstance("p", "/cfg", nil).OnSecondInstanceLaunch(application.SecondInstanceData{})
}

func TestWithHiddenFlag(t *testing.T) {
	in := make([]string, 1, 4)
	in[0] = "--x"
	got := withHiddenFlag(in)
	if !slices.Equal(got, []string{"--x", HiddenFlag}) {
		t.Errorf("withHiddenFlag: %q", got)
	}
	if extended := in[:2]; extended[1] == HiddenFlag {
		t.Error("withHiddenFlag записал в массив вызывающего")
	}
	if got := withHiddenFlag([]string{HiddenFlag}); !slices.Equal(got, []string{HiddenFlag}) {
		t.Errorf("повтор флага: %q", got)
	}
	if got := withHiddenFlag(nil); !slices.Equal(got, []string{HiddenFlag}) {
		t.Errorf("без аргументов: %q", got)
	}
}

// На Linux автозапуск — файл XDG с HiddenFlag в Exec; выключение удаляет файл.
func TestAutostartLinux(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("файл XDG — только Linux")
	}
	cfg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfg)
	m := Autostart(nil, autostart.Entry{Slug: "demo", Name: "Demo", Exec: "/opt/demo/demo"})
	if on, err := m.Enabled(); on || err != nil {
		t.Fatalf("до включения: %v, %v", on, err)
	}
	if err := m.SetEnabled(true); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(cfg, "autostart", "demo.desktop")
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "Exec=/opt/demo/demo "+HiddenFlag+"\n") {
		t.Errorf("файл автозапуска:\n%s", data)
	}
	if on, err := m.Enabled(); !on || err != nil {
		t.Errorf("после включения: %v, %v", on, err)
	}
	if err := m.SetEnabled(false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Errorf("файл после выключения: %v", err)
	}
}

func screen(x, y, w, h int) *application.Screen {
	r := application.Rect{X: x, Y: y, Width: w, Height: h}
	return &application.Screen{Bounds: r, WorkArea: r}
}

func defaultOptions() application.WebviewWindowOptions {
	return application.WebviewWindowOptions{Width: 1280, Height: 800, MinWidth: 960, MinHeight: 600}
}

// Годные границы подставляются смещением от рабочей области своего экрана,
// негодные — нет; развёрнутость переносится и без границ.
func TestApplyWindowState(t *testing.T) {
	screens := []*application.Screen{screen(0, 0, 1920, 1080), screen(1920, 0, 2560, 1440)}
	bounds := func(x, y, w, h int) windowstate.State {
		return windowstate.State{Bounds: windowstate.Rect{X: x, Y: y, Width: w, Height: h}}
	}

	o := defaultOptions()
	if !applyWindowState(&o, bounds(2020, 50, 1000, 700), screens) {
		t.Fatal("годные границы на втором экране отклонены")
	}
	if o.Width != 1000 || o.Height != 700 || o.InitialPosition != application.WindowXY ||
		o.Screen != screens[1] || o.X != 100 || o.Y != 50 || o.StartState != application.WindowStateNormal {
		t.Errorf("параметры: %dx%d %v экран %v смещение %d,%d состояние %v", o.Width, o.Height, o.InitialPosition, o.Screen, o.X, o.Y, o.StartState)
	}

	for name, st := range map[string]windowstate.State{
		"за экранами":        bounds(5000, 5000, 1000, 700),
		"меньше минимума":    bounds(10, 10, 500, 400),
		"заголовок за краем": bounds(10, -200, 1000, 700),
	} {
		o := defaultOptions()
		if applyWindowState(&o, st, screens) {
			t.Errorf("%s: границы подставлены", name)
		}
		if o.Width != 1280 || o.Height != 800 || o.Screen != nil || o.InitialPosition != application.WindowCentered {
			t.Errorf("%s: умолчания изменены: %+v", name, o)
		}
	}

	o = defaultOptions()
	if applyWindowState(&o, windowstate.State{Maximised: true, Bounds: windowstate.Rect{X: 9000, Y: 9000, Width: 1000, Height: 700}}, screens) {
		t.Error("границы за экранами подставлены")
	}
	if o.StartState != application.WindowStateMaximised {
		t.Error("развёрнутое окно не развернётся")
	}

	o = defaultOptions()
	if applyWindowState(&o, bounds(10, 10, 1000, 700), nil) || o.Width != 1280 {
		t.Error("без экранов границы подставлены")
	}
	o = defaultOptions()
	if applyWindowState(&o, bounds(10, 10, 1000, 700), []*application.Screen{screens[0], nil}) || o.Width != 1280 {
		t.Error("со списком экранов, где есть nil, границы подставлены")
	}
}

// RestoreWindow без файла и без приложения оставляет умолчания.
func TestRestoreWindowWithoutState(t *testing.T) {
	o := defaultOptions()
	RestoreWindow(nil, &o, filepath.Join(t.TempDir(), "window.json"))
	if o.Width != 1280 || o.Screen != nil || o.StartState != application.WindowStateNormal {
		t.Errorf("умолчания изменены: %+v", o)
	}
	path := filepath.Join(t.TempDir(), "window.json")
	if err := windowstate.Save(path, windowstate.State{Maximised: true, Bounds: windowstate.Rect{Width: 1000, Height: 700}}); err != nil {
		t.Fatal(err)
	}
	RestoreWindow(nil, &o, path)
	if o.StartState != application.WindowStateMaximised || o.Width != 1280 {
		t.Errorf("без приложения: %+v", o)
	}
}

func TestScreenOf(t *testing.T) {
	areas := []windowstate.Rect{{Width: 1920, Height: 1080}, {X: 1920, Width: 1920, Height: 1080}}
	for _, tt := range []struct {
		b    windowstate.Rect
		want int
	}{
		{windowstate.Rect{X: 100, Y: 100, Width: 800, Height: 600}, 0},
		{windowstate.Rect{X: 2000, Y: 100, Width: 800, Height: 600}, 1},
		{windowstate.Rect{X: 1600, Y: 100, Width: 800, Height: 600}, 1}, // правее границы больше
		{windowstate.Rect{X: 1300, Y: 100, Width: 800, Height: 600}, 0},
		{windowstate.Rect{X: 9000, Y: 100, Width: 800, Height: 600}, -1},
		{windowstate.Rect{X: 1920, Y: 0, Width: 0, Height: 600}, -1},
	} {
		if got := screenOf(tt.b, areas); got != tt.want {
			t.Errorf("screenOf(%+v) = %d, want %d", tt.b, got, tt.want)
		}
	}
}

// Свёрнутое и полноэкранное окно не меняют сохранённое, у развёрнутого
// остаются границы до разворота; файл пишется только при изменении.
func TestWindowTracker(t *testing.T) {
	path := filepath.Join(t.TempDir(), "window.json")
	tr := &windowTracker{path: path}
	tr.save()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("файл записан без известных границ")
	}

	normal := windowstate.Rect{X: 10, Y: 20, Width: 1000, Height: 700}
	tr.observe(false, false, false, normal)
	tr.observe(true, false, false, windowstate.Rect{X: -32000, Y: -32000, Width: 160, Height: 28})
	tr.observe(false, true, false, windowstate.Rect{Width: 1920, Height: 1080})
	tr.observe(false, false, true, windowstate.Rect{Width: 1920, Height: 1050})
	tr.observe(false, false, false, windowstate.Rect{X: 5, Y: 5})
	tr.observe(false, false, true, windowstate.Rect{Width: 1920, Height: 1050})
	tr.save()
	st, ok := windowstate.Load(path)
	if !ok || st.Bounds != normal || !st.Maximised {
		t.Fatalf("сохранено %+v (%v), want %+v развёрнутое", st, ok, normal)
	}

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	tr.save()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Error("файл переписан без изменений")
	}
	tr.observe(false, false, false, windowstate.Rect{X: 30, Y: 40, Width: 1100, Height: 750})
	tr.save()
	if st, ok := windowstate.Load(path); !ok || st.Bounds.X != 30 || st.Maximised {
		t.Errorf("после изменения: %+v (%v)", st, ok)
	}
}

func TestNotifierIDs(t *testing.T) {
	n := &Notifier{prefix: "demo"}
	if a, b := n.nextID(), n.nextID(); a != "demo-1" || b != "demo-2" {
		t.Errorf("идентификаторы: %s, %s", a, b)
	}
}

// Меню без трея перестраивать нечего.
func TestTrayRefreshWithoutTray(t *testing.T) {
	var nilTray *Tray
	nilTray.Refresh()
	(&Tray{items: func() []TrayItem { return []TrayItem{{Label: "x"}} }}).Refresh()
}

// Поздняя установка окна: на Linux — всегда, на других ОС — только если
// сохранённые границы не удалось подставить до запуска.
func TestNeedsLate(t *testing.T) {
	cases := []struct {
		goos string
		p    lateWindow
		want bool
	}{
		{"linux", lateWindow{}, true},
		{"linux", lateWindow{saved: true, applied: true}, true},
		{"windows", lateWindow{}, false},
		{"windows", lateWindow{saved: true, applied: true}, false},
		{"windows", lateWindow{saved: true}, true},
		{"darwin", lateWindow{saved: true}, true},
	}
	for _, c := range cases {
		if got := needsLate(c.goos, c.p); got != c.want {
			t.Errorf("needsLate(%s, %+v) = %v, want %v", c.goos, c.p, got, c.want)
		}
	}
}

// Цель поздней установки: абсолютные сохранённые границы, если они годны,
// иначе размер по умолчанию; разворот — по сохранённому признаку.
func TestLateTarget(t *testing.T) {
	work := application.Rect{X: 1920, Y: 37, Width: 2560, Height: 1403}
	screens := []*application.Screen{screen(0, 0, 1920, 1080), {Bounds: application.Rect{X: 1920, Width: 2560, Height: 1440}, WorkArea: work}}
	base := lateWindow{width: 1280, height: 800, minWidth: 960, minHeight: 600}
	saved := windowstate.State{Bounds: windowstate.Rect{X: 2300, Y: 200, Width: 1100, Height: 700}}

	p := base
	p.state, p.saved = saved, true
	b, have, max := lateTarget(p, screens)
	if !have || b != saved.Bounds || max {
		t.Errorf("годные границы: %+v %v %v", b, have, max)
	}

	p.state.Maximised = true
	if _, _, max := lateTarget(p, screens); !max {
		t.Error("развёрнутое окно не развернётся")
	}

	for name, p := range map[string]lateWindow{
		"нет файла":   base,
		"за экранами": {state: windowstate.State{Bounds: windowstate.Rect{X: 9000, Y: 9000, Width: 1100, Height: 700}}, saved: true, width: 1280, height: 800, minWidth: 960, minHeight: 600},
	} {
		b, have, max := lateTarget(p, screens)
		if have || b != (windowstate.Rect{Width: 1280, Height: 800}) || max {
			t.Errorf("%s: %+v %v %v", name, b, have, max)
		}
	}
	if _, have, _ := lateTarget(lateWindow{state: saved, saved: true, width: 1280, height: 800}, nil); have {
		t.Error("без экранов границы годны")
	}
}

// Расхождение на высоту заголовка поправляется сдвигом положения, большое —
// нет; без сохранённых границ проверяется только размер.
func TestLateCheck(t *testing.T) {
	want := windowstate.Rect{X: 2300, Y: 200, Width: 1100, Height: 700}
	pos := windowstate.Rect{X: 2300, Y: 200}

	if ok, p := lateCheck(want, true, pos, want); !ok || p != pos {
		t.Errorf("совпадение: %v %+v", ok, p)
	}
	ok, p := lateCheck(want, true, pos, windowstate.Rect{X: 2300, Y: 237, Width: 1100, Height: 700})
	if ok || p != (windowstate.Rect{X: 2300, Y: 163}) {
		t.Errorf("смещение заголовка: %v %+v", ok, p)
	}
	ok, p = lateCheck(want, true, pos, windowstate.Rect{X: 100, Y: 100, Width: 1100, Height: 700})
	if ok || p != pos {
		t.Errorf("отказ оконного менеджера двигает окно: %v %+v", ok, p)
	}
	if ok, _ := lateCheck(want, true, pos, windowstate.Rect{X: 2300, Y: 200, Width: 960, Height: 600}); ok {
		t.Error("размер не применён, а проверка прошла")
	}
	def := windowstate.Rect{Width: 1280, Height: 800}
	if ok, _ := lateCheck(def, false, windowstate.Rect{}, windowstate.Rect{X: 320, Y: 177, Width: 1280, Height: 800}); !ok {
		t.Error("размер по умолчанию применён, а проверка не прошла")
	}
	if ok, _ := lateCheck(def, false, windowstate.Rect{}, windowstate.Rect{X: 480, Y: 277, Width: 960, Height: 600}); ok {
		t.Error("окно по минимуму принято за размер по умолчанию")
	}
}

// Закреплённые границы переживают промежуточные наблюдения до разворота,
// после разворота окно снова отслеживается; закрепление истекает.
func TestWindowTrackerPin(t *testing.T) {
	now := time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)
	tr := &windowTracker{path: filepath.Join(t.TempDir(), "window.json"), now: func() time.Time { return now }}
	restored := windowstate.Rect{X: 2300, Y: 200, Width: 1100, Height: 700}
	tr.pin(restored, 2*time.Second)
	tr.observe(false, false, false, windowstate.Rect{X: 2300, Y: 237, Width: 1280, Height: 763})
	tr.observe(false, false, true, windowstate.Rect{X: 1920, Y: 69, Width: 3440, Height: 1371})
	if tr.st.Bounds != restored || !tr.st.Maximised {
		t.Fatalf("после разворота: %+v", tr.st)
	}
	moved := windowstate.Rect{X: 2400, Y: 300, Width: 1000, Height: 650}
	tr.observe(false, false, false, moved)
	if tr.st.Bounds != moved || tr.st.Maximised {
		t.Errorf("после восстановления окна: %+v", tr.st)
	}

	tr.pin(restored, 2*time.Second)
	now = now.Add(3 * time.Second)
	tr.observe(false, false, false, moved)
	if tr.st.Bounds != moved {
		t.Errorf("закрепление не истекло: %+v", tr.st)
	}
}
