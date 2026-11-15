package autostart

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testEntry(exe string, args ...string) Entry {
	return Entry{Slug: "desktop-app", Name: "Desktop App", Comment: "Пример", Icon: "desktop-app", Exec: exe, Args: args}
}

func TestEnableDisable(t *testing.T) {
	config := t.TempDir()
	m := XDG(config, testEntry("/opt/My Apps/desktop-app", "--hidden"))
	path := filepath.Join(config, "autostart", "desktop-app.desktop")

	if on, err := m.Enabled(); err != nil || on {
		t.Fatalf("до включения: %v, %v", on, err)
	}
	if err := m.SetEnabled(true); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := "[Desktop Entry]\nType=Application\nName=Desktop App\nComment=Пример\n" +
		"Exec=\"/opt/My Apps/desktop-app\" --hidden\nIcon=desktop-app\nTerminal=false\nX-GNOME-Autostart-enabled=true\n"
	if string(data) != want {
		t.Fatalf("файл:\n%s\nожидался:\n%s", data, want)
	}
	if on, err := m.Enabled(); err != nil || !on {
		t.Fatalf("после включения: %v, %v", on, err)
	}
	// Повторное включение перезаписывает файл и не ломает его.
	if err := m.SetEnabled(true); err != nil {
		t.Fatal(err)
	}

	if err := m.SetEnabled(false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("файл не удалён: %v", err)
	}
	if on, _ := m.Enabled(); on {
		t.Error("после выключения автозапуск включён")
	}
	if err := m.SetEnabled(false); err != nil {
		t.Fatalf("повторное выключение: %v", err)
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 0 {
		t.Errorf("в каталоге autostart остались файлы: %v", entries)
	}
}

func TestEnabledReadsFile(t *testing.T) {
	base := "[Desktop Entry]\nType=Application\nName=App\nExec=/usr/bin/app\n"
	tests := []struct {
		name    string
		content string
		want    bool
	}{
		{"обычная запись", base, true},
		{"Hidden=true", base + "Hidden=true\n", false},
		{"Hidden с пробелами", base + "Hidden = true\n", false},
		{"Hidden=false", base + "Hidden=false\n", true},
		{"GNOME выключил", base + "X-GNOME-Autostart-enabled=false\n", false},
		{"GNOME включил", base + "X-GNOME-Autostart-enabled=true\n", true},
		{"Hidden в первой строке группы", "[Desktop Entry]\nHidden=true\nName=App\n", false},
		{"Hidden в другой группе не считается", base + "[Desktop Action x]\nHidden=true\n", true},
		{"закомментированный Hidden", base + "# Hidden=true\n", true},
		{"CRLF", strings.ReplaceAll(base+"Hidden=true\n", "\n", "\r\n"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			config := t.TempDir()
			path := filepath.Join(config, "autostart", "app.desktop")
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(tt.content), 0o644); err != nil {
				t.Fatal(err)
			}
			got, err := XDG(config, Entry{Slug: "app"}).Enabled()
			if err != nil || got != tt.want {
				t.Errorf("Enabled = %v, %v; want %v", got, err, tt.want)
			}
		})
	}
}

// Включение поверх отключённой пользователем записи снова её включает.
func TestEnableOverHidden(t *testing.T) {
	config := t.TempDir()
	m := XDG(config, testEntry("/usr/bin/app"))
	if err := m.SetEnabled(true); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(config, "autostart", "desktop-app.desktop")
	data, _ := os.ReadFile(path)
	if err := os.WriteFile(path, append(data, "Hidden=true\n"...), 0o644); err != nil {
		t.Fatal(err)
	}
	if on, _ := m.Enabled(); on {
		t.Fatal("Hidden=true, а автозапуск включён")
	}
	if err := m.SetEnabled(true); err != nil {
		t.Fatal(err)
	}
	if on, _ := m.Enabled(); !on {
		t.Error("повторное включение не сняло Hidden")
	}
}

func TestEnabledReadError(t *testing.T) {
	config := t.TempDir()
	// На месте файла каталог: прочитать нельзя, это ошибка, а не «выключено».
	if err := os.MkdirAll(filepath.Join(config, "autostart", "app.desktop"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := XDG(config, Entry{Slug: "app"}).Enabled(); err == nil {
		t.Error("ожидалась ошибка чтения")
	}
}

func TestExecLine(t *testing.T) {
	tests := []struct {
		name string
		exe  string
		args []string
		want string
	}{
		{"простой путь", "/usr/bin/app", nil, `/usr/bin/app`},
		{"с аргументом", "/usr/bin/app", []string{"--hidden"}, `/usr/bin/app --hidden`},
		{"пробел", "/home/a b/App", nil, `"/home/a b/App"`},
		{"кавычка и доллар", `/x/$HOME"q`, nil, `"/x/\\$HOME\\"q"`},
		{"обратная кавычка", "/x/`id`", nil, "\"/x/\\\\`id\\\\`\""},
		{"обратная косая", `/x/a\b`, nil, `"/x/a\\\\b"`},
		{"процент", "/x/100%", []string{"--name=%u"}, `/x/100%% --name=%%u`},
		{"одинарная кавычка", "/x/it's", nil, `"/x/it's"`},
		{"спецсимволы", "/x/a;b&c|d", nil, `"/x/a;b&c|d"`},
		{"пустой аргумент", "/usr/bin/app", []string{""}, `/usr/bin/app ""`},
		{"перевод строки", "/x/a\nb", nil, `"/x/a\nb"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ExecLine(tt.exe, tt.args...); got != tt.want {
				t.Errorf("ExecLine = %s, want %s", got, tt.want)
			}
		})
	}
}

func TestRenderRejects(t *testing.T) {
	tests := []struct {
		name string
		e    Entry
	}{
		{"пустой slug", Entry{Name: "A", Exec: "/a"}},
		{"slug с путём", Entry{Slug: "../x", Name: "A", Exec: "/a"}},
		{"slug с обратной косой", Entry{Slug: `a\b`, Name: "A", Exec: "/a"}},
		{"пустое название", Entry{Slug: "a", Exec: "/a"}},
		{"пустой Exec", Entry{Slug: "a", Name: "A"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := Render(tt.e); err == nil {
				t.Error("ожидалась ошибка")
			}
		})
	}
	// Отказ Render не создаёт ни файла, ни каталога.
	config := t.TempDir()
	if err := XDG(config, Entry{Slug: "a"}).SetEnabled(true); err == nil {
		t.Fatal("ожидалась ошибка")
	}
	if entries, _ := os.ReadDir(config); len(entries) != 0 {
		t.Errorf("появились записи %v", entries)
	}
}

func TestRenderEscapesValues(t *testing.T) {
	data, err := Render(Entry{Slug: "a", Name: "A\nB", Comment: `c\d`, Exec: "/a"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "\nName=A\\nB\n") || !strings.Contains(string(data), "\nComment=c\\\\d\n") {
		t.Errorf("значения не экранированы:\n%s", data)
	}
}

func TestExecutable(t *testing.T) {
	if got, err := Executable("/home/me/Apps/App.AppImage"); err != nil || got != "/home/me/Apps/App.AppImage" {
		t.Errorf("Executable(APPIMAGE) = %q, %v", got, err)
	}
	got, err := Executable("")
	if err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(got) {
		t.Errorf("путь не абсолютный: %s", got)
	}
	if info, err := os.Lstat(got); err != nil || info.Mode()&os.ModeSymlink != 0 {
		t.Errorf("путь не существует или остался ссылкой: %s, %v", got, err)
	}
}
