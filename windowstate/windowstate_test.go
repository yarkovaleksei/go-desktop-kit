package windowstate

import (
	"os"
	"path/filepath"
	"testing"
)

var (
	minSize = Rect{Width: 960, Height: 600}
	primary = Rect{X: 0, Y: 0, Width: 1920, Height: 1040} // рабочая область без панели
	second  = Rect{X: 1920, Y: 0, Width: 2560, Height: 1400}
	laptop  = Rect{X: 0, Y: 0, Width: 1280, Height: 760}
)

func TestUsable(t *testing.T) {
	tests := []struct {
		name    string
		state   State
		screens []Rect
		want    State
		ok      bool
	}{
		{
			name:    "окно на основном экране",
			state:   State{Bounds: Rect{100, 80, 1200, 800}},
			screens: []Rect{primary},
			want:    State{Bounds: Rect{100, 80, 1200, 800}}, ok: true,
		},
		{
			name:    "окно на втором экране, который есть",
			state:   State{Bounds: Rect{2200, 100, 1200, 800}},
			screens: []Rect{primary, second},
			want:    State{Bounds: Rect{2200, 100, 1200, 800}}, ok: true,
		},
		{
			name:    "окно на втором экране, которого больше нет",
			state:   State{Bounds: Rect{2200, 100, 1200, 800}},
			screens: []Rect{primary},
			want:    State{}, ok: false,
		},
		{
			name:    "окно меньше минимума",
			state:   State{Bounds: Rect{100, 100, 800, 600}},
			screens: []Rect{primary},
			want:    State{}, ok: false,
		},
		{
			name:    "окно меньше минимума по высоте",
			state:   State{Bounds: Rect{100, 100, 1200, 500}},
			screens: []Rect{primary},
			want:    State{}, ok: false,
		},
		{
			name:    "окно больше экрана ужимается до рабочей области",
			state:   State{Bounds: Rect{-50, 10, 2400, 1200}},
			screens: []Rect{laptop},
			want:    State{Bounds: Rect{0, 0, 1280, 760}}, ok: true,
		},
		{
			name:    "окно шире экрана, высота помещается",
			state:   State{Bounds: Rect{200, 50, 1500, 700}},
			screens: []Rect{laptop},
			want:    State{Bounds: Rect{0, 50, 1280, 700}}, ok: true,
		},
		{
			name:    "экран меньше минимума не подходит",
			state:   State{Bounds: Rect{0, 0, 1000, 700}},
			screens: []Rect{{0, 0, 800, 600}},
			want:    State{}, ok: false,
		},
		{
			name:    "окно видно на треть — остаётся как есть",
			state:   State{Bounds: Rect{1520, 100, 1200, 800}},
			screens: []Rect{primary},
			want:    State{Bounds: Rect{1520, 100, 1200, 800}}, ok: true,
		},
		{
			name:    "окно видно на полоску меньше порога",
			state:   State{Bounds: Rect{1850, 100, 1200, 800}},
			screens: []Rect{primary},
			want:    State{}, ok: false,
		},
		{
			name:    "верх окна над экраном — заголовок недоступен",
			state:   State{Bounds: Rect{100, -50, 1200, 800}},
			screens: []Rect{primary},
			want:    State{}, ok: false,
		},
		{
			name:    "верх окна у самого низа экрана",
			state:   State{Bounds: Rect{100, 1020, 1200, 800}},
			screens: []Rect{primary},
			want:    State{}, ok: false,
		},
		{
			name:    "окно на стыке экранов — берётся тот, где его больше",
			state:   State{Bounds: Rect{1700, 100, 1200, 800}},
			screens: []Rect{primary, second},
			want:    State{Bounds: Rect{1700, 100, 1200, 800}}, ok: true,
		},
		{
			name:    "развёрнутое окно сохраняет флаг",
			state:   State{Bounds: Rect{100, 80, 1200, 800}, Maximised: true},
			screens: []Rect{primary},
			want:    State{Bounds: Rect{100, 80, 1200, 800}, Maximised: true}, ok: true,
		},
		{
			name:    "развёрнутое окно на пропавшем экране — только флаг",
			state:   State{Bounds: Rect{2200, 100, 1200, 800}, Maximised: true},
			screens: []Rect{primary},
			want:    State{Maximised: true}, ok: false,
		},
		{
			name:    "пустой список экранов",
			state:   State{Bounds: Rect{100, 80, 1200, 800}},
			screens: nil,
			want:    State{}, ok: false,
		},
		{
			name:    "пустые границы",
			state:   State{},
			screens: []Rect{primary},
			want:    State{}, ok: false,
		},
		{
			name:    "экран слева с отрицательными координатами",
			state:   State{Bounds: Rect{-1800, 100, 1200, 800}},
			screens: []Rect{{-1920, 0, 1920, 1080}, primary},
			want:    State{Bounds: Rect{-1800, 100, 1200, 800}}, ok: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := Usable(tt.state, tt.screens, minSize)
			if ok != tt.ok || got != tt.want {
				t.Errorf("Usable = %+v, %v; want %+v, %v", got, ok, tt.want, tt.ok)
			}
		})
	}
}

func TestSaveLoad(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state", "window.json")
	want := State{Bounds: Rect{-10, 20, 1200, 800}, Maximised: true}
	if err := Save(path, want); err != nil {
		t.Fatal(err)
	}
	got, ok := Load(path)
	if !ok || got != want {
		t.Errorf("Load = %+v, %v; want %+v", got, ok, want)
	}
	data, _ := os.ReadFile(path)
	wantFile := "{\n  \"bounds\": {\n    \"x\": -10,\n    \"y\": 20,\n    \"width\": 1200,\n    \"height\": 800\n  },\n  \"maximised\": true\n}\n"
	if string(data) != wantFile {
		t.Errorf("файл:\n%s\nожидался:\n%s", data, wantFile)
	}
}

func TestLoadBroken(t *testing.T) {
	tests := []struct {
		name    string
		content *string
	}{
		{"нет файла", nil},
		{"испорченный JSON", ptr(`{"bounds": {"x": `)},
		{"пустой файл", ptr(``)},
		{"не тот тип", ptr(`{"bounds": {"x": "left"}}`)},
		{"массив", ptr(`[1, 2]`)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "w.json")
			if tt.content != nil {
				if err := os.WriteFile(path, []byte(*tt.content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if got, ok := Load(path); ok || got != (State{}) {
				t.Errorf("Load = %+v, %v; want пусто, false", got, ok)
			}
		})
	}
}

func TestSaveRejects(t *testing.T) {
	dir := t.TempDir()
	tests := []struct {
		name  string
		path  string
		state State
	}{
		{"нулевая ширина", filepath.Join(dir, "a.json"), State{Bounds: Rect{0, 0, 0, 600}}},
		{"отрицательная высота", filepath.Join(dir, "b.json"), State{Bounds: Rect{0, 0, 800, -1}}},
		{"пустой путь", "", State{Bounds: Rect{0, 0, 800, 600}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := Save(tt.path, tt.state); err == nil {
				t.Error("ожидалась ошибка")
			}
		})
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("появились файлы %v", entries)
	}
}

func ptr(s string) *string { return &s }
