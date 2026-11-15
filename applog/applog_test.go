package applog

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func open(t *testing.T, o Options) *Log {
	t.Helper()
	l, err := Open(o)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestRotation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "logs", "app.log")
	l := open(t, Options{Path: path, MaxSize: 512})
	defer l.Close()
	for i := range 20 {
		l.Logger().Info("запись", "n", i, "pad", strings.Repeat("x", 40))
	}
	old, err := os.ReadFile(path + ".1")
	if err != nil {
		t.Fatalf("нет файла .1: %v", err)
	}
	cur, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(cur) == 0 || len(cur) > 512 || len(old) > 512 {
		t.Fatalf("размеры: текущий %d, .1 %d", len(cur), len(old))
	}
	if !strings.Contains(string(cur), "n=19") {
		t.Fatalf("последняя запись не в текущем файле: %s", cur)
	}
}

func TestRotationKeepsExistingSize(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.log")
	if err := os.WriteFile(path, []byte(strings.Repeat("y", 500)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	l := open(t, Options{Path: path, MaxSize: 512})
	l.Logger().Info("после перезапуска", "pad", strings.Repeat("x", 40))
	l.Close()
	if _, err := os.Stat(path + ".1"); err != nil {
		t.Fatal("ротация не учла размер существующего файла")
	}
}

func TestRecent(t *testing.T) {
	tests := []struct {
		name  string
		limit int
		write func(l *Log)
		want  []string
		wantN int
	}{
		{
			name:  "только Warn и выше, новые первыми",
			limit: 5,
			write: func(l *Log) {
				l.Logger().Info("инфо")
				l.Logger().Warn("предупреждение", "k", "v")
				l.Logger().Error("ошибка")
			},
			want:  []string{"ошибка", "предупреждение k=v"},
			wantN: 2,
		},
		{
			name:  "не больше лимита",
			limit: 3,
			write: func(l *Log) {
				for i := range 10 {
					l.Logger().Warn(fmt.Sprintf("w%d", i))
				}
			},
			want:  []string{"w9", "w8", "w7"},
			wantN: 3,
		},
		{
			name:  "лимит по умолчанию",
			limit: 0,
			write: func(l *Log) {
				for i := range DefaultRecent + 5 {
					l.Logger().Error(fmt.Sprintf("e%d", i))
				}
			},
			wantN: DefaultRecent,
		},
		{
			name:  "атрибуты логгера и группы попадают в сообщение",
			limit: 5,
			write: func(l *Log) {
				l.Logger().With("svc", "updater").WithGroup("http").With("code", 500).Warn("сбой", "try", 2)
			},
			want:  []string{"сбой svc=updater http.code=500 http.try=2"},
			wantN: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := open(t, Options{Path: filepath.Join(t.TempDir(), "app.log"), Recent: tt.limit})
			defer l.Close()
			tt.write(l)
			got := l.Recent()
			if len(got) != tt.wantN {
				t.Fatalf("записей %d, ожидалось %d", len(got), tt.wantN)
			}
			for i, msg := range tt.want {
				if got[i].Message != msg {
					t.Errorf("[%d] %q, ожидалось %q", i, got[i].Message, msg)
				}
			}
		})
	}
}

func TestGroupInFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.log")
	l := open(t, Options{Path: path})
	l.Logger().WithGroup("http").With("code", 500).Warn("сбой")
	l.Close()
	data, _ := os.ReadFile(path)
	if !strings.Contains(string(data), " http.code=500") || strings.Contains(string(data), "http.http.") {
		t.Fatalf("%s", data)
	}
}

func TestLevel(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.log")
	l := open(t, Options{Path: path, Level: -4})
	l.Logger().Debug("отладка")
	l.Close()
	if data, _ := os.ReadFile(path); !strings.Contains(string(data), "отладка") {
		t.Fatal("Level не применился")
	}
}

func TestPreviousCrash(t *testing.T) {
	start := time.Date(2026, 11, 15, 10, 0, 0, 0, time.UTC)
	now = func() time.Time { return start }
	defer func() { now = time.Now }()
	tests := []struct {
		name   string
		prev   func(dir string)
		crash  bool
		zeroAt bool
	}{
		{name: "первый запуск", prev: func(string) {}},
		{
			name: "прошлый сеанс закрыт",
			prev: func(dir string) { open(t, Options{Path: filepath.Join(dir, "app.log")}).Close() },
		},
		{
			name:  "прошлый сеанс без Close",
			prev:  func(dir string) { l := open(t, Options{Path: filepath.Join(dir, "app.log")}); l.file.close() },
			crash: true,
		},
		{
			name:   "повреждённый маркер",
			prev:   func(dir string) { os.WriteFile(filepath.Join(dir, MarkerName), []byte("{"), 0o600) },
			crash:  true,
			zeroAt: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			tt.prev(dir)
			l := open(t, Options{Path: filepath.Join(dir, "app.log")})
			defer l.Close()
			c := l.PreviousCrash()
			if (c != nil) != tt.crash {
				t.Fatalf("сбой: %+v", c)
			}
			if c != nil && c.StartedAt.IsZero() != tt.zeroAt {
				t.Fatalf("StartedAt %v", c.StartedAt)
			}
			if c != nil && !tt.zeroAt && !c.StartedAt.Equal(start) {
				t.Fatalf("StartedAt %v, ожидалось %v", c.StartedAt, start)
			}
		})
	}
}

func TestCloseTwiceAndWriteAfter(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.log")
	l := open(t, Options{Path: path})
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	if err := l.Close(); err != nil {
		t.Fatalf("повторный Close: %v", err)
	}
	l.Logger().Error("после закрытия")
	if data, _ := os.ReadFile(path); strings.Contains(string(data), "после закрытия") {
		t.Fatal("запись после Close попала в файл")
	}
}

func TestPermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("права Unix")
	}
	dir := filepath.Join(t.TempDir(), "logs")
	path := filepath.Join(dir, "app.log")
	l := open(t, Options{Path: path, MaxSize: 64})
	l.Logger().Info(strings.Repeat("x", 100))
	l.Logger().Info(strings.Repeat("x", 100))
	l.Close()
	for p, want := range map[string]os.FileMode{dir: 0o700, path: 0o600, path + ".1": 0o600, filepath.Join(dir, MarkerName): 0o600} {
		info, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != want {
			t.Errorf("%s: %o, ожидалось %o", filepath.Base(p), got, want)
		}
	}
}

func TestOpenErrors(t *testing.T) {
	if _, err := Open(Options{}); err == nil {
		t.Fatal("пустой путь")
	}
	file := filepath.Join(t.TempDir(), "file")
	os.WriteFile(file, nil, 0o600)
	if _, err := Open(Options{Path: filepath.Join(file, "app.log")}); err == nil {
		t.Fatal("каталог журнала — файл")
	}
}
