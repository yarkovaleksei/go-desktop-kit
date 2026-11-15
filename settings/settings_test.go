package settings

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sync"
	"testing"
)

type prefs struct {
	Theme string            `json:"theme"`
	Zoom  float64           `json:"zoom"`
	Roots []string          `json:"roots"`
	Extra map[string]string `json:"extra"`
}

func defaults() prefs { return prefs{Theme: "system", Zoom: 1, Roots: []string{}} }

func newStore(t *testing.T) (*Store[prefs], string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config", "settings.json")
	return New(path, 2, defaults), path
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestLoadMissing(t *testing.T) {
	s, path := newStore(t)
	got, err := s.Load()
	if err != nil || !reflect.DeepEqual(got, defaults()) || s.Broken() {
		t.Fatalf("Load = %+v, %v, Broken=%v", got, err, s.Broken())
	}
	if _, err := os.Stat(filepath.Dir(path)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Load создал каталог: %v", err)
	}
}

func TestSaveAndLoad(t *testing.T) {
	s, path := newStore(t)
	want := prefs{Theme: "dark", Zoom: 1.5, Roots: []string{"/a"}, Extra: map[string]string{"k": "v"}}
	if err := s.Save(want); err != nil {
		t.Fatal(err)
	}
	got, err := s.Load()
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("Load = %+v, %v; want %+v", got, err, want)
	}
	wantFile := "{\n  \"version\": 2,\n  \"data\": {\n    \"theme\": \"dark\",\n    \"zoom\": 1.5,\n    \"roots\": [\n      \"/a\"\n    ],\n    \"extra\": {\n      \"k\": \"v\"\n    }\n  }\n}\n"
	if f := read(t, path); f != wantFile {
		t.Errorf("файл:\n%s\nожидался:\n%s", f, wantFile)
	}
	if runtime.GOOS != "windows" {
		if info, _ := os.Stat(filepath.Dir(path)); info.Mode().Perm() != 0o700 {
			t.Errorf("права каталога %v, want 0700", info.Mode().Perm())
		}
		if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
			t.Errorf("права файла %v, want 0600", info.Mode().Perm())
		}
	}
	// Load возвращает новое значение: правка результата не видна следующему Load.
	got.Roots[0] = "/changed"
	got.Extra["k"] = "changed"
	again, _ := s.Load()
	if !reflect.DeepEqual(again, want) {
		t.Errorf("Load вернул общее с прошлым вызовом значение: %+v", again)
	}
}

func TestLoadFile(t *testing.T) {
	tests := []struct {
		name    string
		content string
		want    prefs
		wantErr error
	}{
		{"нет ключей — умолчания", `{"version": 2, "data": {}}`, defaults(), nil},
		{"часть ключей", `{"version": 2, "data": {"theme": "light"}}`, prefs{Theme: "light", Zoom: 1, Roots: []string{}}, nil},
		{"старая версия читается", `{"version": 1, "data": {"zoom": 2}}`, prefs{Theme: "system", Zoom: 2, Roots: []string{}}, nil},
		{"data null", `{"version": 2, "data": null}`, defaults(), nil},
		{"без data", `{"version": 2}`, defaults(), nil},
		{"неизвестные ключи игнорируются", `{"version": 2, "data": {"new": 1}}`, defaults(), nil},
		{"испорченный JSON", `{"version": 2, "data": {"theme": `, defaults(), ErrBroken},
		{"пустой файл", ``, defaults(), ErrBroken},
		{"без версии", `{"theme": "dark"}`, defaults(), ErrBroken},
		{"не тот тип данных", `{"version": 2, "data": {"zoom": "big"}}`, defaults(), ErrBroken},
		{"data не объект", `{"version": 2, "data": [1]}`, defaults(), ErrBroken},
		{"версия новее", `{"version": 3, "data": {"theme": "dark"}}`, defaults(), ErrNewerVersion},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, path := newStore(t)
			write(t, path, tt.content)
			got, err := s.Load()
			if !errors.Is(err, tt.wantErr) || (tt.wantErr == nil) != (err == nil) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Load = %+v, want %+v", got, tt.want)
			}
			if s.Broken() != (tt.wantErr != nil) {
				t.Errorf("Broken = %v", s.Broken())
			}
			if tt.wantErr != nil {
				// Непригодный файл Save не перезаписывает.
				if err := s.Save(prefs{Theme: "x"}); !errors.Is(err, tt.wantErr) {
					t.Errorf("Save err = %v, want %v", err, tt.wantErr)
				}
				if f := read(t, path); f != tt.content {
					t.Errorf("файл изменён: %q", f)
				}
			}
		})
	}
}

// Испорченный файл запрещает запись, пока его не исправят или не удалят.
func TestBrokenRecovers(t *testing.T) {
	s, path := newStore(t)
	write(t, path, `{oops`)
	if _, err := s.Load(); !errors.Is(err, ErrBroken) || !s.Broken() {
		t.Fatalf("Load err = %v, Broken = %v", err, s.Broken())
	}
	if err := s.Save(defaults()); !errors.Is(err, ErrBroken) {
		t.Fatalf("Save err = %v", err)
	}

	// Пользователь исправил файл.
	write(t, path, `{"version": 2, "data": {"theme": "dark"}}`)
	if err := s.Save(prefs{Theme: "light"}); err != nil {
		t.Fatalf("Save после исправления: %v", err)
	}
	if s.Broken() {
		t.Error("Broken остался true после исправления")
	}

	// Пользователь удалил испорченный файл.
	write(t, path, `{oops`)
	if _, err := s.Load(); err == nil {
		t.Fatal("ожидалась ошибка")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := s.Save(prefs{Theme: "light"}); err != nil {
		t.Fatalf("Save после удаления: %v", err)
	}
}

// Save без предварительного Load тоже не затирает испорченный файл.
func TestSaveWithoutLoadKeepsBroken(t *testing.T) {
	s, path := newStore(t)
	write(t, path, `not json`)
	if err := s.Save(defaults()); !errors.Is(err, ErrBroken) || !s.Broken() {
		t.Fatalf("Save err = %v, Broken = %v", err, s.Broken())
	}
	if f := read(t, path); f != `not json` {
		t.Errorf("файл изменён: %q", f)
	}
}

func TestSaveMarshalError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.json")
	s := New[map[string]any](path, 1, nil)
	if err := s.Save(map[string]any{"ch": make(chan int)}); err == nil {
		t.Fatal("ожидалась ошибка сериализации")
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("файл создан: %v", err)
	}
}

func TestNilDefaults(t *testing.T) {
	s := New[prefs](filepath.Join(t.TempDir(), "s.json"), 1, nil)
	got, err := s.Load()
	if err != nil || !reflect.DeepEqual(got, prefs{}) {
		t.Errorf("Load = %+v, %v", got, err)
	}
}

func TestNewRejectsVersion(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("New с версией 0 должен паниковать")
		}
	}()
	New[prefs]("x", 0, nil)
}

func TestConcurrentLoadSave(t *testing.T) {
	s, _ := newStore(t)
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(2)
		go func() {
			defer wg.Done()
			if err := s.Save(prefs{Theme: "t", Zoom: float64(i), Roots: []string{"r"}}); err != nil {
				t.Error(err)
			}
		}()
		go func() {
			defer wg.Done()
			got, err := s.Load()
			if err != nil {
				t.Error(err)
				return
			}
			got.Roots = append(got.Roots, "x")
			_ = s.Broken()
		}()
	}
	wg.Wait()
	got, err := s.Load()
	if err != nil || got.Theme != "t" {
		t.Errorf("итог: %+v, %v", got, err)
	}
}
