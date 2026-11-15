package procrun

import (
	"context"
	"log/slog"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

// briefLimit — сколько символов stderr и ошибки попадает в журнал.
const briefLimit = 200

// Logged оборачивает Runner: каждый запуск попадает в журнал — имя программы,
// код завершения, длительность и краткая ошибка. Аргументы и первая строка
// stderr пишутся только через redact: вызывающий знает, где в них секреты.
// При redact == nil аргументы и вывод в журнал не попадают.
func Logged(r Runner, log *slog.Logger, redact func(string) string) Runner {
	return logged{r: r, log: log, redact: redact}
}

type logged struct {
	r      Runner
	log    *slog.Logger
	redact func(string) string
}

func (l logged) Run(ctx context.Context, c Command) (Result, error) {
	started := time.Now()
	res, err := l.r.Run(ctx, c)
	attrs := []any{slog.String("program", filepath.Base(c.Path))}
	if l.redact != nil && len(c.Args) > 0 {
		attrs = append(attrs, slog.String("args", l.redact(strings.Join(c.Args, " "))))
	}
	attrs = append(attrs, slog.Int("code", res.Code), slog.Int64("ms", time.Since(started).Milliseconds()))
	switch {
	case err != nil:
		l.log.Warn("программа не выполнена", append(attrs, slog.String("error", l.brief(err.Error(), true)))...)
	case res.Code != 0:
		if text := l.brief(string(res.Stderr), false); text != "" {
			attrs = append(attrs, slog.String("stderr", text))
		}
		l.log.Warn("программа завершилась с ненулевым кодом", attrs...)
	default:
		l.log.Info("программа выполнена", attrs...)
	}
	return res, err
}

// brief — первая непустая строка текста после redact, не длиннее briefLimit
// символов. Текст ошибки пакета (own) пишется и без redact, но через него,
// если он задан: в ошибку запуска попадает путь программы.
func (l logged) brief(s string, own bool) string {
	if l.redact == nil && !own {
		return ""
	}
	for line := range strings.SplitSeq(s, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			s = line
			break
		}
	}
	if l.redact != nil {
		s = l.redact(s)
	}
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > briefLimit {
		s = string([]rune(s)[:briefLimit]) + "…"
	}
	return s
}
