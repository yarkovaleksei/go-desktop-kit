package smoke

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
)

func readReport(t *testing.T, path string) Report {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var rep Report
	if err := json.Unmarshal(raw, &rep); err != nil {
		t.Fatal(err)
	}
	return rep
}

func TestComplete(t *testing.T) {
	tests := []struct {
		name       string
		reports    []Report // по порядку прихода
		wantPassed bool
		wantReport Report
	}{
		{
			name:       "фронтенд ответил",
			reports:    []Report{{App: "app", Version: "1.2.3", FrontendReady: true}},
			wantPassed: true,
			wantReport: Report{Passed: true, App: "app", Version: "1.2.3", FrontendReady: true},
		},
		{
			name:       "таймаут",
			reports:    []Report{{App: "app", Error: "таймаут"}},
			wantReport: Report{App: "app", Error: "таймаут"},
		},
		{
			name:       "поздний успех не перезаписывает таймаут",
			reports:    []Report{{App: "app", Error: "таймаут"}, {App: "app", FrontendReady: true}},
			wantReport: Report{App: "app", Error: "таймаут"},
		},
		{
			name:       "поздний таймаут не перезаписывает успех",
			reports:    []Report{{App: "app", FrontendReady: true}, {App: "app", Error: "таймаут"}},
			wantPassed: true,
			wantReport: Report{Passed: true, App: "app", FrontendReady: true},
		},
		{
			name:       "фронтенд ответил, но с ошибкой",
			reports:    []Report{{App: "app", FrontendReady: true, Error: "сбой привязок"}},
			wantReport: Report{App: "app", FrontendReady: true, Error: "сбой привязок"},
		},
		{
			name:       "Passed от вызывающего игнорируется",
			reports:    []Report{{Passed: true, App: "app"}},
			wantReport: Report{App: "app"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "smoke", "report.json")
			r := New(path)
			if r.Done() || r.Passed() {
				t.Fatal("исход принят до Complete")
			}
			for _, rep := range tt.reports {
				if err := r.Complete(rep); err != nil {
					t.Fatal(err)
				}
			}
			if !r.Done() || r.Passed() != tt.wantPassed {
				t.Errorf("Done = %v, Passed = %v, want Passed %v", r.Done(), r.Passed(), tt.wantPassed)
			}
			if got := readReport(t, path); got != tt.wantReport {
				t.Errorf("отчёт %+v, want %+v", got, tt.wantReport)
			}
		})
	}
}

func TestCompleteWriteFailure(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "file")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		path string
	}{
		{"путь — каталог", dir},
		{"родитель — файл", filepath.Join(blocker, "report.json")},
		{"пустой путь", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := New(tt.path)
			if err := r.Complete(Report{FrontendReady: true}); err == nil {
				t.Fatal("ожидалась ошибка записи")
			}
			if r.Passed() {
				t.Error("отчёт не записан, но проверка пройдена")
			}
			// Повторный успех после сбоя записи тоже не засчитывается.
			_ = r.Complete(Report{FrontendReady: true})
			if r.Passed() {
				t.Error("повторный Complete засчитал проверку")
			}
		})
	}
}

func TestReportPerm(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("на Windows права Unix не поддерживаются")
	}
	dir := t.TempDir()
	fresh := filepath.Join(dir, "new", "report.json")
	existing := filepath.Join(dir, "existing.json")
	if err := os.WriteFile(existing, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{fresh, existing} {
		if err := New(path).Complete(Report{FrontendReady: true}); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != filePerm {
			t.Errorf("%s: права %v, want %v", path, info.Mode().Perm(), os.FileMode(filePerm))
		}
	}
	if info, _ := os.Stat(filepath.Dir(fresh)); info.Mode().Perm() != dirPerm {
		t.Errorf("права каталога %v, want %v", info.Mode().Perm(), os.FileMode(dirPerm))
	}
}

func TestReportJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "r.json")
	if err := New(path).Complete(Report{App: "app", Version: "0.0.1-dev", FrontendReady: true}); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	want := "{\n  \"passed\": true,\n  \"app\": \"app\",\n  \"version\": \"0.0.1-dev\",\n  \"frontendReady\": true\n}\n"
	if string(raw) != want {
		t.Errorf("\nполучено  %q\nожидалось %q", raw, want)
	}
}

// Фронтенд, таймер и завершение приходят одновременно: исход один и файл целый.
func TestCompleteConcurrent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "r.json")
	r := New(path)
	var wg sync.WaitGroup
	for i := range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if i%2 == 0 {
				_ = r.Complete(Report{FrontendReady: true})
			} else {
				_ = r.Complete(Report{Error: "таймаут"})
			}
			_ = r.Passed()
		}()
	}
	wg.Wait()
	if got := readReport(t, path); got.Passed != r.Passed() {
		t.Errorf("отчёт %+v расходится с Passed() = %v", got, r.Passed())
	}
}
