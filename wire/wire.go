// Package wire готовит ответы Wails-сервисов к TS-контракту: nil-срезы и nil-словари становятся пустыми.
//
// Контракт фронтенда не различает «нет списка» и «пустой список»: массивы
// и словари всегда приходят как [] и {}, а сгенерированные bindings объявляют
// их не-null. encoding/json кодирует nil-срез и nil-словарь как null, поэтому
// гарантию даёт Fill на границе сервиса.
package wire

import "reflect"

// Fill возвращает глубокую копию значения, в которой все достижимые nil-срезы
// и nil-словари заменены пустыми. Обходятся экспортируемые поля структур,
// элементы срезов, массивов и словарей, значения за указателями и интерфейсами.
// Указатели и интерфейсы, равные nil (nullable-поля контракта), остаются nil.
// Исходное значение не меняется: срезы, словари и значения за указателями
// в результате новые. Неэкспортируемые поля копируются как есть и не обходятся.
// Значение не должно содержать циклов через указатели.
func Fill[T any](value T) T {
	v := reflect.ValueOf(&value).Elem()
	out := reflect.New(v.Type())
	out.Elem().Set(fill(v))
	return *out.Interface().(*T)
}

// Done применяет Fill к результату метода сервиса, не трогая ошибку:
// return wire.Done(s.store.List(ctx)).
func Done[T any](value T, err error) (T, error) { return Fill(value), err }

// fill возвращает заполненную копию v того же типа.
func fill(v reflect.Value) reflect.Value {
	t := v.Type()
	switch v.Kind() {
	case reflect.Pointer:
		if v.IsNil() {
			return v
		}
		p := reflect.New(t.Elem())
		p.Elem().Set(fill(v.Elem()))
		return p
	case reflect.Interface:
		if v.IsNil() {
			return v
		}
		out := reflect.New(t).Elem()
		out.Set(fill(v.Elem()))
		return out
	case reflect.Struct:
		out := reflect.New(t).Elem()
		out.Set(v)
		for i := range t.NumField() {
			if t.Field(i).IsExported() {
				out.Field(i).Set(fill(v.Field(i)))
			}
		}
		return out
	case reflect.Slice:
		if v.IsNil() {
			return reflect.MakeSlice(t, 0, 0)
		}
		// Байты не содержат коллекций, а json кодирует их строкой: копировать нечего.
		if t.Elem().Kind() == reflect.Uint8 {
			return v
		}
		out := reflect.MakeSlice(t, v.Len(), v.Len())
		for i := range v.Len() {
			out.Index(i).Set(fill(v.Index(i)))
		}
		return out
	case reflect.Array:
		out := reflect.New(t).Elem()
		for i := range v.Len() {
			out.Index(i).Set(fill(v.Index(i)))
		}
		return out
	case reflect.Map:
		if v.IsNil() {
			return reflect.MakeMap(t)
		}
		out := reflect.MakeMapWithSize(t, v.Len())
		iter := v.MapRange()
		for iter.Next() {
			out.SetMapIndex(iter.Key(), fill(iter.Value()))
		}
		return out
	default:
		return v
	}
}
