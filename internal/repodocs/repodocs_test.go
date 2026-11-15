package repodocs

import (
	"flag"
	"os"
	"path/filepath"
	"testing"

	kitdocs "github.com/yarkovaleksei/go-desktop-kit/repodocs"
)

// update перезаписывает карту кода: `task docs:map`.
var update = flag.Bool("update", false, "перезаписать docs/code-map.md")

// root — корень репозитория относительно каталога пакета.
const root = "../.."

func config() kitdocs.Config {
	return kitdocs.Config{
		Root:        root,
		Areas:       Areas,
		MapCommand:  "task docs:map",
		TaskRunners: []string{"wails3 task", "task"},
	}
}

// TestCodeMap требует, чтобы карта кода покрывала все пакеты и совпадала с
// закоммиченной. Падение после добавления пакета — сигнал внести его в
// Areas, написать комментарий пакета и выполнить `task docs:map`.
func TestCodeMap(t *testing.T) {
	c := config()
	if *update {
		text, err := kitdocs.RenderCodeMap(c)
		if err != nil {
			t.Fatalf("карта кода не собирается:\n%v", err)
		}
		file := filepath.Join(root, filepath.FromSlash(kitdocs.DefaultCodeMap))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	for _, p := range kitdocs.CheckCodeMap(c) {
		t.Error(p)
	}
}

// TestDocs не даёт документам сослаться на то, чего в репозитории нет:
// файлы, якоря, пути и задачи Taskfile.
func TestDocs(t *testing.T) {
	for _, p := range kitdocs.CheckDocs(config()) {
		t.Error(p)
	}
}
