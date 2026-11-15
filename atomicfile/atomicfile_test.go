package atomicfile

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

// noTemps проверяет, что в каталоге не осталось временных файлов.
func noTemps(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), tmpSuffix) {
			t.Errorf("остался временный файл %s", e.Name())
		}
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestWriteFileReplaces(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.txt")
	for _, content := range []string{"первое", "второе, длиннее первого", ""} {
		if err := WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := readFile(t, path); got != content {
			t.Errorf("содержимое %q, want %q", got, content)
		}
	}
	noTemps(t, dir)
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Errorf("в каталоге %d записей, want 1", len(entries))
	}
}

func TestWriteFileMissingDir(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "missing", "a.txt")
	err := WriteFile(path, []byte("x"), 0o600)
	if !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("err = %v, want fs.ErrNotExist", err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		t.Errorf("появились записи %v: каталоги создаваться не должны", entries)
	}
}

func TestWriteFileTargetIsDir(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "sub")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := WriteFile(target, []byte("x"), 0o600); err == nil {
		t.Fatal("запись поверх каталога должна дать ошибку")
	}
	if info, err := os.Stat(target); err != nil || !info.IsDir() {
		t.Errorf("каталог испорчен: %v %v", info, err)
	}
	noTemps(t, dir)
}

func TestWriteFilePerm(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("на Windows права Unix не поддерживаются")
	}
	tests := []struct {
		name     string
		existing fs.FileMode // 0 — файла нет
		perm     fs.FileMode
		want     fs.FileMode
	}{
		{"новый файл получает perm", 0, 0o600, 0o600},
		{"новый файл 0640", 0, 0o640, 0o640},
		{"существующий 0644 сохраняет права", 0o644, 0o600, 0o644},
		{"существующий 0600 сохраняет права", 0o600, 0o644, 0o600},
		{"существующий 0755 сохраняет права", 0o755, 0o600, 0o755},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "f")
			if tt.existing != 0 {
				if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(path, tt.existing); err != nil {
					t.Fatal(err)
				}
			}
			if err := WriteFile(path, []byte("new"), tt.perm); err != nil {
				t.Fatal(err)
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if got := info.Mode().Perm(); got != tt.want {
				t.Errorf("права %v, want %v", got, tt.want)
			}
		})
	}
}

// Сбой посреди записи не портит существующий файл и не оставляет временных.
func TestWriteFileFailureKeepsOld(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.json")
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	boom := errors.New("диск отвалился")
	orig := writeData
	writeData = func(f *os.File, data []byte) error {
		_, _ = f.Write(data[:len(data)/2])
		return boom
	}
	t.Cleanup(func() { writeData = orig })

	if err := WriteFile(path, []byte("новое содержимое"), 0o600); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want %v", err, boom)
	}
	if got := readFile(t, path); got != "old" {
		t.Errorf("файл испорчен: %q", got)
	}
	noTemps(t, dir)
}

func TestWriteJSON(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "s.json")
	v := struct {
		A int               `json:"a"`
		B string            `json:"b"`
		C map[string]string `json:"c"`
	}{1, "<x> & y", map[string]string{"k": "v"}}
	if err := WriteJSON(path, v); err != nil {
		t.Fatal(err)
	}
	want := "{\n  \"a\": 1,\n  \"b\": \"<x> & y\",\n  \"c\": {\n    \"k\": \"v\"\n  }\n}\n"
	if got := readFile(t, path); got != want {
		t.Errorf("\nполучено  %q\nожидалось %q", got, want)
	}
	if runtime.GOOS != "windows" {
		if info, _ := os.Stat(path); info.Mode().Perm() != JSONPerm {
			t.Errorf("права %v, want %v", info.Mode().Perm(), JSONPerm)
		}
	}
	noTemps(t, dir)
}

func TestWriteJSONMarshalErrorKeepsFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "s.json")
	if err := os.WriteFile(path, []byte(`{"a":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var unsupported *json.UnsupportedTypeError
	if err := WriteJSON(path, map[string]any{"ch": make(chan int)}); !errors.As(err, &unsupported) {
		t.Fatalf("err = %v, want *json.UnsupportedTypeError", err)
	}
	if got := readFile(t, path); got != `{"a":1}` {
		t.Errorf("файл изменён: %q", got)
	}
	noTemps(t, dir)
}

func TestReadJSON(t *testing.T) {
	type doc struct {
		A int `json:"a"`
	}
	tests := []struct {
		name      string
		content   *string // nil — файла нет
		wantFound bool
		wantErr   bool
		want      doc
	}{
		{"нет файла", nil, false, false, doc{}},
		{"корректный", ptr(`{"a": 7}`), true, false, doc{A: 7}},
		{"испорченный", ptr(`{"a": `), true, true, doc{}},
		{"пустой", ptr(``), true, true, doc{}},
		{"мусор после значения", ptr(`{"a":1} x`), true, true, doc{}},
		{"не тот тип", ptr(`{"a":"str"}`), true, true, doc{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "d.json")
			if tt.content != nil {
				if err := os.WriteFile(path, []byte(*tt.content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			var got doc
			found, err := ReadJSON(path, &got)
			if found != tt.wantFound || (err != nil) != tt.wantErr {
				t.Fatalf("ReadJSON = %v, %v; want found=%v err=%v", found, err, tt.wantFound, tt.wantErr)
			}
			if !tt.wantErr && got != tt.want {
				t.Errorf("значение %+v, want %+v", got, tt.want)
			}
		})
	}
}

// Одновременные записи не дают смеси: файл всегда целиком одно из значений.
func TestWriteFileConcurrent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("на Windows параллельная замена одного файла упирается в ErrBusy")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "c.txt")
	contents := []string{strings.Repeat("a", 64<<10), strings.Repeat("b", 32<<10), strings.Repeat("c", 16<<10)}
	var wg sync.WaitGroup
	for i := range 30 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := WriteFile(path, []byte(contents[i%len(contents)]), 0o600); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	got := readFile(t, path)
	ok := false
	for _, c := range contents {
		ok = ok || got == c
	}
	if !ok {
		t.Errorf("файл содержит смесь записей (длина %d)", len(got))
	}
	noTemps(t, dir)
}

func ptr(s string) *string { return &s }
