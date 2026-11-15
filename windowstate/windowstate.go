// Package windowstate сохраняет размер и положение окна между запусками и проверяет, что их можно восстановить.
//
// Пакет — чистая геометрия и файл, о Wails он не знает: экраны и границы окна
// передаёт вызывающий (wailsx). Файл имеет вид
// {"bounds": {"x", "y", "width", "height"}, "maximised": false}; в bounds
// лежат обычные (не развёрнутые) границы окна. Запись атомарная (atomicfile).
package windowstate

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/yarkovaleksei/go-desktop-kit/atomicfile"
)

// Пороги видимости окна на экране, в точках.
const (
	// MinVisible — сколько окна по ширине и высоте должно оказаться на экране.
	MinVisible = 100
	// TitleBar — высота полосы у верхнего края окна, за которую его можно
	// перетащить: она должна быть на экране.
	TitleBar = 30
)

// dirPerm — права каталога, если его приходится создать.
const dirPerm = 0o700

// Rect — прямоугольник в координатах рабочего стола.
type Rect struct {
	X      int `json:"x"`
	Y      int `json:"y"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

// State — сохранённое состояние окна. Bounds — обычные границы, к которым окно
// вернётся из развёрнутого состояния.
type State struct {
	Bounds    Rect `json:"bounds"`
	Maximised bool `json:"maximised"`
}

// Load читает состояние из path. Нет файла или он испорчен — (State{}, false)
// без ошибки: вызывающий берёт размер по умолчанию.
func Load(path string) (State, bool) {
	var s State
	found, err := atomicfile.ReadJSON(path, &s)
	if !found || err != nil {
		return State{}, false
	}
	return s, true
}

// Save атомарно записывает состояние в path; каталог создаётся при необходимости.
func Save(path string, s State) error {
	if s.Bounds.Width <= 0 || s.Bounds.Height <= 0 {
		return fmt.Errorf("windowstate: пустые границы окна %+v", s.Bounds)
	}
	if path == "" {
		return errors.New("windowstate: путь не задан")
	}
	if err := os.MkdirAll(filepath.Dir(path), dirPerm); err != nil {
		return fmt.Errorf("windowstate: каталог: %w", err)
	}
	return atomicfile.WriteJSON(path, s)
}

// Usable проверяет, что сохранённое окно можно восстановить на текущих экранах.
// screens — рабочие области экранов; у minSize учитываются только Width и Height.
//
// Окно годится, если оно не меньше минимума и хотя бы на одном экране видно
// не меньше MinVisible×MinVisible точек, а полоса TitleBar у его верхнего края
// лежит на этом экране. Окно больше экрана ужимается до его рабочей области
// и сдвигается в неё; если экран меньше минимума, такой экран не подходит.
// Из подходящих экранов берётся тот, где видно больше всего окна.
//
// При false вызывающий берёт размер и положение по умолчанию; в возвращённом
// State тогда заполнен только Maximised, чтобы развёрнутое окно развернулось
// и на новом экране.
func Usable(s State, screens []Rect, minSize Rect) (State, bool) {
	fallback := State{Maximised: s.Maximised}
	b := s.Bounds
	if b.Width < minSize.Width || b.Height < minSize.Height || b.Width <= 0 || b.Height <= 0 {
		return fallback, false
	}
	best, bestArea := Rect{}, -1
	for _, scr := range screens {
		if scr.Width < minSize.Width || scr.Height < minSize.Height || scr.Width <= 0 || scr.Height <= 0 {
			continue
		}
		w := overlap(b.X, b.Width, scr.X, scr.Width)
		h := overlap(b.Y, b.Height, scr.Y, scr.Height)
		if w < MinVisible || h < MinVisible {
			continue
		}
		if b.Y < scr.Y || b.Y > scr.Y+scr.Height-TitleBar {
			continue
		}
		if w*h > bestArea {
			best, bestArea = scr, w*h
		}
	}
	if bestArea < 0 {
		return fallback, false
	}
	if b.Width > best.Width {
		b.X, b.Width = best.X, best.Width
	}
	if b.Height > best.Height {
		b.Y, b.Height = best.Y, best.Height
	}
	return State{Bounds: b, Maximised: s.Maximised}, true
}

// overlap — длина пересечения отрезков [a, a+al) и [b, b+bl).
func overlap(a, al, b, bl int) int {
	return max(0, min(a+al, b+bl)-max(a, b))
}
