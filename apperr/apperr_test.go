package apperr

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"strings"
	"testing"
)

func TestNewAndWrap(t *testing.T) {
	base := errors.New("диск полон")
	tests := []struct {
		name       string
		err        *Error
		wantCode   string
		wantParams map[string]string
		wantText   string
		wantCause  error
	}{
		{"без параметров", New("settings.broken"), "settings.broken", nil, "settings.broken", nil},
		{"с параметрами", New("write.conflict", "path", "/a", "reason", "changed"), "write.conflict",
			map[string]string{"path": "/a", "reason": "changed"}, "write.conflict map[path:/a reason:changed]", nil},
		{"ключ без значения отброшен", New("x.y", "path", "/a", "lost"), "x.y",
			map[string]string{"path": "/a"}, "x.y map[path:/a]", nil},
		{"одинокий ключ", New("x.y", "lost"), "x.y", nil, "x.y", nil},
		{"обёртка", Wrap(base, "write.failed", "path", "/a"), "write.failed",
			map[string]string{"path": "/a"}, "write.failed map[path:/a]: диск полон", base},
		{"обёртка без параметров", Wrap(base, "write.failed"), "write.failed", nil, "write.failed: диск полон", base},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.err.Code != tt.wantCode {
				t.Errorf("Code = %q, want %q", tt.err.Code, tt.wantCode)
			}
			if !maps.Equal(tt.err.Params, tt.wantParams) {
				t.Errorf("Params = %v, want %v", tt.err.Params, tt.wantParams)
			}
			if got := tt.err.Error(); got != tt.wantText {
				t.Errorf("Error() = %q, want %q", got, tt.wantText)
			}
			if got := tt.err.Unwrap(); got != tt.wantCause {
				t.Errorf("Unwrap() = %v, want %v", got, tt.wantCause)
			}
		})
	}
}

// errors.As находит *Error через обёртку %w, errors.Is видит исходную ошибку.
func TestErrorsAsThroughWrap(t *testing.T) {
	inner := Wrap(fs.ErrNotExist, "settings.missing", "path", "/cfg.json")
	tests := []struct {
		name string
		err  error
	}{
		{"напрямую", inner},
		{"одна обёртка", fmt.Errorf("загрузка настроек: %w", inner)},
		{"две обёртки", fmt.Errorf("старт: %w", fmt.Errorf("загрузка настроек: %w", inner))},
		{"errors.Join", errors.Join(errors.New("другая"), inner)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var e *Error
			if !errors.As(tt.err, &e) || e != inner {
				t.Fatalf("errors.As не нашёл исходную *Error: %v", tt.err)
			}
			if !errors.Is(tt.err, fs.ErrNotExist) {
				t.Errorf("errors.Is не видит исходную ошибку через *Error")
			}
		})
	}
}

func TestMarshalJSON(t *testing.T) {
	secret := errors.New("open /srv/секрет: permission denied")
	tests := []struct {
		name string
		err  *Error
		want string
	}{
		{"без параметров", New("update.no-release"), `{"code":"update.no-release","params":{}}`},
		{"с параметрами", New("write.conflict", "path", "/a"), `{"code":"write.conflict","params":{"path":"/a"}}`},
		{"вложенная ошибка не уходит", Wrap(secret, "write.failed"), `{"code":"write.failed","params":{}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, err := json.Marshal(tt.err)
			if err != nil {
				t.Fatal(err)
			}
			if string(b) != tt.want {
				t.Errorf("JSON = %s, want %s", b, tt.want)
			}
			if strings.Contains(string(b), "секрет") || strings.Contains(string(b), "permission") {
				t.Errorf("в JSON попал текст вложенной ошибки: %s", b)
			}
		})
	}
}

// Внутри другой структуры и через интерфейс error JSON тот же: так ошибку видит Wails.
func TestMarshalJSONAsCause(t *testing.T) {
	var cause error = Wrap(errors.New("подробности"), "update.failed", "tag", "v1.2.3")
	b, err := json.Marshal(struct {
		Cause error `json:"cause"`
	}{cause})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"cause":{"code":"update.failed","params":{"tag":"v1.2.3"}}}`
	if string(b) != want {
		t.Errorf("JSON = %s, want %s", b, want)
	}
}

func TestFrom(t *testing.T) {
	known := New("update.no-release", "repo", "o/r")
	foreign := errors.New("connection refused")
	tests := []struct {
		name       string
		err        error
		wantSame   *Error // ожидается именно эта *Error из цепочки
		wantCode   string
		wantParams map[string]string
	}{
		{"своя ошибка", known, known, "update.no-release", map[string]string{"repo": "o/r"}},
		{"своя в обёртке", fmt.Errorf("проверка: %w", known), known, "update.no-release", map[string]string{"repo": "o/r"}},
		{"чужая ошибка", foreign, nil, "app.failed", map[string]string{"detail": "connection refused"}},
		{"чужая в обёртке", fmt.Errorf("запрос: %w", foreign), nil, "app.failed", map[string]string{"detail": "запрос: connection refused"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := From(tt.err, "app.failed")
			if got == nil {
				t.Fatal("From вернул nil")
			}
			if tt.wantSame != nil && got != tt.wantSame {
				t.Errorf("From вернул новую ошибку вместо найденной в цепочке")
			}
			if got.Code != tt.wantCode || !maps.Equal(got.Params, tt.wantParams) {
				t.Errorf("From = %s %v, want %s %v", got.Code, got.Params, tt.wantCode, tt.wantParams)
			}
			if tt.wantSame == nil && !errors.Is(got, tt.err) {
				t.Errorf("запасная ошибка потеряла исходную")
			}
		})
	}
}

func TestFromNil(t *testing.T) {
	if got := From(nil, "app.failed"); got != nil {
		t.Errorf("From(nil) = %v, want nil", got)
	}
}
