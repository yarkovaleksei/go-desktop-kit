package wire

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"
)

type leaf struct {
	Tags []string          `json:"tags"`
	Meta map[string]string `json:"meta"`
}

type node struct {
	Items    []leaf            `json:"items"`
	Optional *leaf             `json:"optional"`
	Present  *leaf             `json:"present"`
	Nested   leaf              `json:"nested"`
	ByID     map[string][]int  `json:"byId"`
	Leaves   map[string]*leaf  `json:"leaves"`
	Pair     [2]leaf           `json:"pair"`
	Any      any               `json:"any"`
	Raw      []byte            `json:"raw"`
	Deep     [][]string        `json:"deep"`
	Count    int               `json:"count"`
	Name     string            `json:"name"`
	Labels   map[string]string `json:"labels"`
	private  []string
}

const emptyLeaf = `{"tags":[],"meta":{}}`

func marshal(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestFillJSON(t *testing.T) {
	tests := []struct {
		name  string
		value any
		want  string
	}{
		{"nil-срез сверху", []string(nil), `[]`},
		{"nil-словарь сверху", map[string]int(nil), `{}`},
		{"nil-интерфейс сверху", nil, `null`},
		{"nil-указатель сверху", (*leaf)(nil), `null`},
		{"пустая структура", leaf{}, emptyLeaf},
		{"срез структур", []leaf{{}, {Tags: []string{"a"}}}, `[` + emptyLeaf + `,{"tags":["a"],"meta":{}}]`},
		{"указатель на структуру", &leaf{}, emptyLeaf},
		{"словарь срезов", map[string][]int{"a": nil, "b": {1}}, `{"a":[],"b":[1]}`},
		{"словарь указателей", map[string]*leaf{"a": {}, "b": nil}, `{"a":` + emptyLeaf + `,"b":null}`},
		{"срез срезов", [][]string{nil, {"x"}}, `[[],["x"]]`},
		{"массив структур", [2]leaf{}, `[` + emptyLeaf + `,` + emptyLeaf + `]`},
		{"структура в интерфейсе", any(leaf{}), emptyLeaf},
		{"nil-байты", []byte(nil), `""`},
		{"скаляр", 42, `42`},
		{"всё вместе", node{
			Items:   []leaf{{}},
			Present: &leaf{},
			ByID:    map[string][]int{"a": nil},
			Leaves:  map[string]*leaf{"x": {}},
			Any:     leaf{},
			Raw:     []byte("hi"),
			Deep:    [][]string{nil},
			Count:   3,
			Name:    "n",
		}, `{"items":[` + emptyLeaf + `],"optional":null,"present":` + emptyLeaf + `,"nested":` + emptyLeaf +
			`,"byId":{"a":[]},"leaves":{"x":` + emptyLeaf + `},"pair":[` + emptyLeaf + `,` + emptyLeaf + `],"any":` + emptyLeaf +
			`,"raw":"aGk=","deep":[[]],"count":3,"name":"n","labels":{}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := marshal(t, Fill(tt.value)); got != tt.want {
				t.Errorf("\nполучено %s\nожидалось %s", got, tt.want)
			}
		})
	}
}

// Fill сохраняет тип: результат приводится к тому же типу без утверждений.
func TestFillTyped(t *testing.T) {
	if got := Fill([]string(nil)); got == nil || len(got) != 0 {
		t.Errorf("Fill([]string(nil)) = %#v", got)
	}
	if got := Fill(map[string]int(nil)); got == nil {
		t.Error("Fill(nil map) остался nil")
	}
	if got := Fill[*leaf](nil); got != nil {
		t.Errorf("nil-указатель стал %v", got)
	}
	var e error
	if got := Fill(e); got != nil {
		t.Errorf("nil-интерфейс стал %v", got)
	}
	got := Fill(node{private: []string{"p"}})
	if !reflect.DeepEqual(got.private, []string{"p"}) {
		t.Errorf("неэкспортируемое поле не скопировано: %v", got.private)
	}
}

// Исходное значение не меняется — ни сама структура, ни то, что за указателями,
// в срезах и словарях. Результат не делит с исходным изменяемую память.
func TestFillDoesNotMutate(t *testing.T) {
	present := &leaf{}
	items := []leaf{{}}
	byID := map[string][]int{"a": nil}
	leaves := map[string]*leaf{"x": {}}
	src := node{Items: items, Present: present, ByID: byID, Leaves: leaves, Any: &leaf{}, Deep: [][]string{nil}}
	before := marshal(t, src)

	got := Fill(src)

	if after := marshal(t, src); after != before {
		t.Fatalf("исходное значение изменилось:\nдо    %s\nпосле %s", before, after)
	}
	if present.Tags != nil || items[0].Tags != nil || byID["a"] != nil || leaves["x"].Tags != nil || src.Deep[0] != nil {
		t.Fatal("Fill изменил память, достижимую из исходного значения")
	}
	if got.Present == present || got.Leaves["x"] == leaves["x"] {
		t.Error("результат делит указатели с исходным значением")
	}
	got.Items[0].Tags = append(got.Items[0].Tags, "new")
	got.ByID["b"] = []int{1}
	if items[0].Tags != nil || len(byID) != 1 {
		t.Error("результат делит срезы или словари с исходным значением")
	}
}

func TestDone(t *testing.T) {
	boom := errors.New("boom")
	got, err := Done([]leaf(nil), boom)
	if err != boom {
		t.Errorf("ошибка = %v, want %v", err, boom)
	}
	if marshal(t, got) != `[]` {
		t.Errorf("Done не применил Fill: %s", marshal(t, got))
	}
}
