package archtest

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestRepoRules проверяет сам модуль go-desktop-kit.
func TestRepoRules(t *testing.T) {
	root, module, err := FindModuleRoot(".")
	if err != nil {
		t.Fatal(err)
	}
	violations, err := Check(root, module)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range violations {
		t.Error(v)
	}
}

// TestCheck проверяет, что правила ловят нарушения, на модуле во временном каталоге.
func TestCheck(t *testing.T) {
	const mod = "example.com/kit"

	tests := []struct {
		name  string
		files map[string]string
		want  []string
	}{
		{
			name: "стандартная библиотека, x/sys и свой модуль",
			files: map[string]string{
				"a/a.go": "// Package a делает что-то.\npackage a\n\nimport (\n\t\"fmt\"\n\t\"golang.org/x/sys/unix\"\n\t\"example.com/kit/b\"\n)\n",
				"b/b.go": "// Package b делает что-то.\npackage b\n",
			},
		},
		{
			name: "Wails вне wailsx",
			files: map[string]string{
				"a/a.go": "// Package a делает что-то.\npackage a\n\nimport _ \"github.com/wailsapp/wails/v3/pkg/application\"\n",
			},
			want: []string{"a/a.go: импорт github.com/wailsapp/wails/v3/pkg/application вне wailsx"},
		},
		{
			name: "Wails и D-Bus в wailsx",
			files: map[string]string{
				"wailsx/w.go":      "// Package wailsx связывает с Wails.\npackage wailsx\n\nimport (\n\t_ \"github.com/wailsapp/wails/v3/pkg/application\"\n\t_ \"github.com/godbus/dbus/v5\"\n)\n",
				"wailsx/tray/t.go": "// Package tray делает что-то.\npackage tray\n\nimport _ \"github.com/wailsapp/wails/v3/pkg/events\"\n",
				"wailsx/w_test.go": "package wailsx_test\n\nimport _ \"github.com/wailsapp/wails/v3/pkg/application\"\n",
			},
		},
		{
			name: "D-Bus вне wailsx",
			files: map[string]string{
				"a/a.go": "// Package a делает что-то.\npackage a\n\nimport _ \"github.com/godbus/dbus/v5\"\n",
			},
			want: []string{"a/a.go: запрещённая зависимость github.com/godbus/dbus/v5"},
		},
		{
			name: "сторонняя зависимость в тесте",
			files: map[string]string{
				"a/a.go":      "// Package a делает что-то.\npackage a\n",
				"a/a_test.go": "package a\n\nimport _ \"github.com/stretchr/testify/assert\"\n",
			},
			want: []string{"a/a_test.go: запрещённая зависимость github.com/stretchr/testify/assert"},
		},
		{
			name: "файл чужой ОС проверяется",
			files: map[string]string{
				"a/a.go":         "// Package a делает что-то.\npackage a\n",
				"a/a_windows.go": "//go:build windows\n\npackage a\n\nimport _ \"github.com/some/winlib\"\n",
			},
			want: []string{"a/a_windows.go: запрещённая зависимость github.com/some/winlib"},
		},
		{
			name: "нет комментария пакета",
			files: map[string]string{
				"a/a.go": "package a\n",
			},
			want: []string{"a: нет комментария пакета «// Package a …»"},
		},
		{
			name: "комментарий не по форме",
			files: map[string]string{
				"a/a.go": "// Пакет a делает что-то.\npackage a\n",
			},
			want: []string{"a: нет комментария пакета «// Package a …»"},
		},
		{
			name: "комментарий в одном из файлов пакета",
			files: map[string]string{
				"a/a.go":   "// Package a делает что-то.\npackage a\n",
				"a/doc.go": "package a\n",
			},
		},
		{
			name: "команде достаточно любого комментария",
			files: map[string]string{
				"cmd/tool/main.go": "// Tool делает что-то.\npackage main\n",
			},
		},
		{
			name: "testdata и скрытые каталоги пропускаются",
			files: map[string]string{
				"a/a.go":            "// Package a делает что-то.\npackage a\n",
				"a/testdata/x/x.go": "package x\n\nimport _ \"github.com/wailsapp/wails/v3\"\n",
				".hidden/h.go":      "package h\n",
				"_ignored/i.go":     "package i\n",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, root, "go.mod", "module "+mod+"\n\ngo 1.26.0\n")
			for name, body := range tt.files {
				writeFile(t, root, name, body)
			}
			got, err := Check(root, mod)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("нарушения:\n%s\nожидалось:\n%s", strings.Join(got, "\n"), strings.Join(tt.want, "\n"))
			}
		})
	}
}

// TestFindModuleRoot ищет go.mod от вложенного каталога.
func TestFindModuleRoot(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "go.mod", "// комментарий\nmodule \"example.com/kit\"\n\ngo 1.26.0\n")
	writeFile(t, root, "a/b/c.go", "package b\n")
	gotRoot, gotMod, err := FindModuleRoot(filepath.Join(root, "a", "b"))
	if err != nil {
		t.Fatal(err)
	}
	if gotRoot != root || gotMod != "example.com/kit" {
		t.Errorf("FindModuleRoot = %q, %q; ожидалось %q, %q", gotRoot, gotMod, root, "example.com/kit")
	}
}

func writeFile(t *testing.T, root, name, body string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}
