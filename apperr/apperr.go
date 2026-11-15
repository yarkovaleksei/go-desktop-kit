// Package apperr описывает ошибку для фронтенда: код и параметры без текста для пользователя.
//
// Код — строка вида «область.причина» (update.no-release, settings.broken).
// Текст для человека собирает фронтенд по словарю, подставляя параметры.
// Wails кладёт JSON ошибки в поле cause ошибки вызова, поэтому MarshalJSON
// отдаёт только code и params: текст вложенной ошибки остаётся в журнале
// и в интерфейс не попадает.
package apperr

import (
	"encoding/json"
	"errors"
	"fmt"
)

// DetailParam — параметр, в который From кладёт текст чужой ошибки.
const DetailParam = "detail"

// Error — ошибка с кодом и параметрами. Err — исходная ошибка для журнала
// и для errors.Is и errors.As; во фронтенд она не уходит.
type Error struct {
	Code   string
	Params map[string]string
	Err    error
}

// New создаёт ошибку с кодом и параметрами из пар «ключ, значение»:
// New("write.conflict", "path", p). Ключ без значения в конце отбрасывается.
func New(code string, kv ...string) *Error {
	return &Error{Code: code, Params: pairs(kv)}
}

// Wrap создаёт ошибку с кодом и параметрами поверх исходной ошибки err.
func Wrap(err error, code string, kv ...string) *Error {
	return &Error{Code: code, Params: pairs(kv), Err: err}
}

// From приводит любую ошибку к *Error. Если в цепочке err есть *Error, возвращает
// её. Иначе — ошибку с кодом fallback, текстом err в параметре detail и err
// в качестве исходной. Для nil возвращает nil.
func From(err error, fallback string) *Error {
	if err == nil {
		return nil
	}
	var e *Error
	if errors.As(err, &e) && e != nil {
		return e
	}
	return &Error{Code: fallback, Params: map[string]string{DetailParam: err.Error()}, Err: err}
}

// Error возвращает код, параметры и текст исходной ошибки — строку для журнала.
func (e *Error) Error() string {
	s := e.Code
	if len(e.Params) > 0 {
		// fmt печатает словарь с упорядоченными ключами, строка стабильна.
		s = fmt.Sprintf("%s %v", s, e.Params)
	}
	if e.Err != nil {
		s += ": " + e.Err.Error()
	}
	return s
}

// Unwrap возвращает исходную ошибку.
func (e *Error) Unwrap() error { return e.Err }

// wireError — то, что видит фронтенд. params всегда объект, а не null,
// чтобы контракт на стороне TypeScript не зависел от наличия параметров.
type wireError struct {
	Code   string            `json:"code"`
	Params map[string]string `json:"params"`
}

// MarshalJSON отдаёт только code и params.
func (e *Error) MarshalJSON() ([]byte, error) {
	params := e.Params
	if params == nil {
		params = map[string]string{}
	}
	return json.Marshal(wireError{Code: e.Code, Params: params})
}

func pairs(kv []string) map[string]string {
	if len(kv) < 2 {
		return nil
	}
	m := make(map[string]string, len(kv)/2)
	for i := 0; i+1 < len(kv); i += 2 {
		m[kv[i]] = kv[i+1]
	}
	return m
}
