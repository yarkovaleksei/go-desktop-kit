package procrun

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
)

// fakeRunner возвращает заданный результат и запоминает команду.
type fakeRunner struct {
	res Result
	err error
	got Command
}

func (f *fakeRunner) Run(_ context.Context, c Command) (Result, error) {
	f.got = c
	return f.res, f.err
}

func TestLogged(t *testing.T) {
	mask := func(s string) string { return strings.ReplaceAll(s, "secret", "***") }
	tests := []struct {
		name    string
		res     Result
		err     error
		redact  func(string) string
		level   string
		msg     string
		want    map[string]any
		without []string
	}{
		{
			name:   "успех",
			res:    Result{Code: 0},
			redact: mask,
			level:  "INFO",
			msg:    "программа выполнена",
			want:   map[string]any{"program": "tool", "args": "push --token=***", "code": float64(0)},
		},
		{
			name:   "ненулевой код с первой строкой stderr через redact",
			res:    Result{Code: 2, Stderr: []byte("\n  отказ: secret\nвторая строка")},
			redact: mask,
			level:  "WARN",
			msg:    "программа завершилась с ненулевым кодом",
			want:   map[string]any{"code": float64(2), "stderr": "отказ: ***"},
		},
		{
			name:    "без redact аргументы и вывод не пишутся",
			res:     Result{Code: 2, Stderr: []byte("secret")},
			level:   "WARN",
			msg:     "программа завершилась с ненулевым кодом",
			want:    map[string]any{"program": "tool"},
			without: []string{"args", "stderr"},
		},
		{
			name:  "ошибка запуска",
			res:   Result{Code: -1},
			err:   errors.New("не удалось запустить tool"),
			level: "WARN",
			msg:   "программа не выполнена",
			want:  map[string]any{"code": float64(-1), "error": "не удалось запустить tool"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			log := slog.New(slog.NewJSONHandler(&buf, nil))
			fake := &fakeRunner{res: tt.res, err: tt.err}
			cmd := Command{Path: "/usr/bin/tool", Args: []string{"push", "--token=secret"}}
			res, err := Logged(fake, log, tt.redact).Run(context.Background(), cmd)
			if !errors.Is(err, tt.err) || res.Code != tt.res.Code || fake.got.Path != cmd.Path {
				t.Fatalf("обёртка изменила результат: %v %+v", err, res)
			}
			var rec map[string]any
			if err := json.Unmarshal(buf.Bytes(), &rec); err != nil {
				t.Fatalf("%v: %s", err, buf.Bytes())
			}
			if rec["level"] != tt.level || rec["msg"] != tt.msg {
				t.Fatalf("%v %v", rec["level"], rec["msg"])
			}
			for k, v := range tt.want {
				if rec[k] != v {
					t.Errorf("%s = %v, ожидалось %v", k, rec[k], v)
				}
			}
			for _, k := range tt.without {
				if _, ok := rec[k]; ok {
					t.Errorf("поле %s не должно попасть в журнал: %v", k, rec[k])
				}
			}
			if strings.Contains(buf.String(), "secret") {
				t.Fatalf("секрет попал в журнал: %s", buf.String())
			}
		})
	}
}

// TestLoggedBriefLimit: длинная строка обрезается до briefLimit символов.
func TestLoggedBriefLimit(t *testing.T) {
	l := logged{redact: func(s string) string { return s }}
	got := l.brief(strings.Repeat("я", briefLimit+50), false)
	if n := len([]rune(got)); n != briefLimit+1 || !strings.HasSuffix(got, "…") {
		t.Fatalf("%d символов", n)
	}
}
