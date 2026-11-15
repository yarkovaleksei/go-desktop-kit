package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const appImageHeader = "\x7fELF\x02\x01\x01\x00AI\x02"

// setApp задаёт вшиваемые при сборке имя и название на время теста.
func setApp(t *testing.T, slug, name string) {
	oldApp, oldTitle := app, title
	app, title = slug, name
	t.Cleanup(func() { app, title = oldApp, oldTitle })
}

// sandbox — каталог с файлом AppImage и подменами программ; PATH указывает
// только на него, поэтому настоящие zenity и pkexec недоступны.
type sandbox struct {
	dir, image, capture string
}

func newSandbox(t *testing.T, imageName string) sandbox {
	t.Helper()
	setApp(t, "demo-app", "Demo App")
	dir := t.TempDir()
	s := sandbox{dir: dir, image: filepath.Join(dir, imageName), capture: filepath.Join(dir, "capture")}
	if err := os.WriteFile(s.image, []byte(appImageHeader), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("APPIMAGE", s.image)
	t.Setenv("PATH", dir)
	t.Setenv("CAPTURE", s.capture)
	t.Setenv(retryEnv, "")
	t.Setenv("LC_ALL", "")
	t.Setenv("LC_MESSAGES", "")
	t.Setenv("LANG", "ru_RU.UTF-8")
	return s
}

// script кладёт в каталог подмену программы name.
func (s sandbox) script(t *testing.T, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(s.dir, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

// captured — аргументы последнего вызова подмены, записанные через NUL.
func (s sandbox) captured(t *testing.T) ([]string, bool) {
	t.Helper()
	data, err := os.ReadFile(s.capture)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(data), "\x00"), "\x00"), true
}

// captureArgs — тело подмены, которое записывает свои аргументы и выходит с кодом code.
func captureArgs(code string) string {
	return `for a in "$@"; do printf '%s\0' "$a"; done > "$CAPTURE"; exit ` + code
}

// restrictedHost — система с действующим запретом; userns разрешены, если allowed.
func restrictedHost(s sandbox, restricted, allowed bool, out, errOut *bytes.Buffer) host {
	return host{
		restricted: func() bool { return restricted },
		probe: func() error {
			if allowed {
				return nil
			}
			return errors.New("bwrap: setting up uid map: Permission denied")
		},
		euid:   func() int { return 1000 },
		shell:  "/bin/sh",
		stdout: out,
		stderr: errOut,
	}
}

// TestProfile: путь записан побайтно, имя стабильно и различает пути.
func TestProfile(t *testing.T) {
	setApp(t, "demo-app", "Demo App")
	path := "/tmp/тест с пробелами [*?]/{a,b}/@{HOME}/quote\"\\\n'.AppImage"
	name, body := profile(path)
	if !strings.HasPrefix(name, "demo-app-appimage-") || len(name) != len("demo-app-appimage-")+64 {
		t.Fatalf("имя профиля %q", name)
	}
	for _, unwanted := range []string{"@{HOME}", "[*?]", "{a,b}", "quote\"", "\n'", " с "} {
		if strings.Contains(body, unwanted) {
			t.Errorf("в профиле не экранировано %q:\n%s", unwanted, body)
		}
	}
	if !strings.Contains(body, `"/tmp/\xd1\x82\xd0\xb5\xd1\x81\xd1\x82\x20`) || !strings.Contains(body, "  userns,\n") || !strings.Contains(body, "flags=(unconfined)") {
		t.Errorf("профиль:\n%s", body)
	}
	if other, _ := profile(path + "2"); other == name {
		t.Error("разные пути получили одно имя профиля")
	}
	if again, _ := profile(path); again != name {
		t.Error("имя профиля нестабильно")
	}

	// Синтаксис проверяет системный парсер без загрузки в ядро (-Q).
	parser, err := exec.LookPath("apparmor_parser")
	if err != nil {
		for _, p := range []string{"/sbin/apparmor_parser", "/usr/sbin/apparmor_parser"} {
			if _, err := os.Stat(p); err == nil {
				parser = p
			}
		}
	}
	if parser == "" {
		t.Skip("нет apparmor_parser: синтаксис профиля не проверен")
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "profile")
	if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(parser, "-Q", "-T", "-o", filepath.Join(dir, "compiled"), file).CombinedOutput(); err != nil {
		t.Errorf("профиль не компилируется: %v\n%s", err, out)
	}
}

// TestImagePath: постоянный путь через ссылку, только AppImage типа 2.
func TestImagePath(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "Demo.AppImage")
	if err := os.WriteFile(file, []byte(appImageHeader), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "ярлык")
	if err := os.Symlink(file, link); err != nil {
		t.Fatal(err)
	}
	if got, err := imagePath(link); err != nil || got != file {
		t.Errorf("ссылка: %q %v", got, err)
	}
	short := filepath.Join(dir, "short")
	if err := os.WriteFile(short, []byte("\x7fELF"), 0o755); err != nil {
		t.Fatal(err)
	}
	notType2 := filepath.Join(dir, "elf")
	if err := os.WriteFile(notType2, []byte("\x7fELF\x02\x01\x01\x00AI\x01"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{"", short, notType2, file + "-нет"} {
		if _, err := imagePath(raw); err == nil {
			t.Errorf("принят %q", raw)
		}
	}
}

// TestInstallArgs: pkexec получает системную оболочку, скрипт и отдельными
// аргументами имя и текст профиля — путь не попадает в код оболочки.
func TestInstallArgs(t *testing.T) {
	s := newSandbox(t, "Demo ' $(touch x) [*].AppImage")
	s.script(t, "pkexec", captureArgs("0"))
	var out, errOut bytes.Buffer
	if got := prepare([]string{setupFlag}, restrictedHost(s, true, false, &out, &errOut)); got != 0 {
		t.Fatalf("код %d: %s", got, errOut.String())
	}
	args, ok := s.captured(t)
	name, body := profile(s.image)
	want := []string{"/bin/sh", "-c", installScript, "appimage-bootstrap", name, body}
	if !ok || !reflect.DeepEqual(args, want) {
		t.Errorf("аргументы pkexec:\n%q\nждали:\n%q", args, want)
	}
	if !strings.Contains(out.String(), "Профиль AppArmor настроен. Запустите Demo App") {
		t.Errorf("stdout %q", out.String())
	}
}

// TestInstallScriptRejects: неверное имя профиля останавливает скрипт до
// первого обращения к системе. Подмена id отмечает, что скрипт дошёл до
// проверки root, и сообщает не-root: дальше скрипт не идёт ни при каком имени.
func TestInstallScriptRejects(t *testing.T) {
	dir := t.TempDir()
	reached := filepath.Join(dir, "reached")
	if err := os.WriteFile(filepath.Join(dir, "id"), []byte("#!/bin/sh\n: > \"$REACHED\"\necho 1000\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	hex := strings.Repeat("a", 64)
	tests := []struct {
		name  string
		valid bool
	}{
		{"demo-appimage-" + hex, true},
		{"my-appimage-tool-appimage-" + hex, true},
		{"../../etc/passwd", false},
		{"demo-appimage-../x", false},
		{"demo-appimage-abc", false},
		{"demo-appimage-" + strings.Repeat("z", 64), false},
		{"demo-appimage-" + hex + "0", false},
		{"-appimage-" + hex, false},
		{"Demo-appimage-" + hex, false},
		{"demo/x-appimage-" + hex, false},
		{"demo--appimage-" + hex, false}, // слаг не кончается дефисом
		{"-demo-appimage-" + hex, false},
		{"demo_x-appimage-" + hex, false},
	}
	for _, tt := range tests {
		_ = os.Remove(reached)
		cmd := exec.Command("/bin/sh", "-c", installScript, "test", tt.name, "body")
		cmd.Env = append(os.Environ(), "PATH="+dir+":/usr/bin:/bin", "REACHED="+reached)
		if err := cmd.Run(); err == nil {
			t.Errorf("%q: скрипт завершился успешно без root", tt.name)
		}
		_, err := os.Stat(reached)
		if got := err == nil; got != tt.valid {
			t.Errorf("%q: дошёл до проверки root %v, ждали %v", tt.name, got, tt.valid)
		}
	}
}

// TestStartupDecisions: когда спрашивать, когда ставить и что возвращать.
func TestStartupDecisions(t *testing.T) {
	tests := []struct {
		name                string
		args                []string
		restricted, allowed bool
		zenity              string // тело подмены zenity; пусто — zenity нет
		pkexec              string // тело подмены pkexec; пусто — pkexec нет
		retry               bool
		want                int
		installed           bool
		stderr              string
	}{
		{name: "запрета нет", restricted: false, zenity: "exit 0", pkexec: captureArgs("0"), want: 0},
		{name: "профиль уже есть", restricted: true, allowed: true, zenity: "exit 0", pkexec: captureArgs("0"), want: 0},
		{name: "согласие — установка и перезапуск", args: []string{"аргумент с пробелами"}, restricted: true, zenity: "exit 0", pkexec: captureArgs("0"), want: restart, installed: true},
		{name: "отказ в диалоге", restricted: true, zenity: "exit 1", pkexec: captureArgs("0"), want: 1},
		{name: "GUI-смоук тоже настраивает", args: []string{"--smoke-report", "r.json"}, restricted: true, zenity: "exit 0", pkexec: captureArgs("0"), want: restart, installed: true},
		{name: "автозапуск не спрашивает", args: []string{hiddenFlag}, restricted: true, zenity: "exit 0", pkexec: captureArgs("0"), want: 1, stderr: "--setup-apparmor"},
		{name: "без zenity — команда в stderr", restricted: true, pkexec: captureArgs("0"), want: 1, stderr: "Demo App: нужен профиль AppArmor; выполните: '"},
		{name: "после повтора не спрашивает", restricted: true, zenity: "exit 0", pkexec: captureArgs("0"), retry: true, want: 1, stderr: "всё ещё недоступны"},
		{name: "pkexec отказал", restricted: true, zenity: "exit 0", pkexec: "exit 126", want: 1, stderr: "настройка AppArmor не выполнена"},
		{name: "без pkexec — команда через sudo", restricted: true, zenity: "exit 0", want: 1, stderr: "нет pkexec для установки профиля AppArmor; выполните: sudo '"},
		{name: "явная настройка без запрета", args: []string{setupFlag}, restricted: false, pkexec: captureArgs("0"), want: 0, installed: true},
		{name: "явная настройка, pkexec отказал", args: []string{setupFlag}, restricted: true, pkexec: "exit 1", want: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newSandbox(t, "Demo App.AppImage")
			if tt.zenity != "" {
				s.script(t, "zenity", tt.zenity)
			}
			if tt.pkexec != "" {
				s.script(t, "pkexec", tt.pkexec)
			}
			if tt.retry {
				t.Setenv(retryEnv, "1")
			}
			var out, errOut bytes.Buffer
			got := prepare(tt.args, restrictedHost(s, tt.restricted, tt.allowed, &out, &errOut))
			if got != tt.want {
				t.Errorf("код %d, ждали %d; stderr %q", got, tt.want, errOut.String())
			}
			args, installed := s.captured(t)
			if installed != tt.installed {
				t.Errorf("профиль ставился: %v, ждали %v", installed, tt.installed)
			}
			if installed {
				if name, _ := profile(s.image); len(args) < 5 || args[4] != name {
					t.Errorf("не тот профиль: %q", args)
				}
			}
			if !strings.Contains(errOut.String(), tt.stderr) {
				t.Errorf("в stderr %q нет %q", errOut.String(), tt.stderr)
			}
		})
	}
}

// TestRootInstallsDirectly: под root профиль ставится оболочкой без pkexec.
func TestRootInstallsDirectly(t *testing.T) {
	s := newSandbox(t, "Demo.AppImage")
	shell := filepath.Join(s.dir, "root-shell")
	s.script(t, "root-shell", captureArgs("0"))
	s.script(t, "pkexec", "printf pkexec > \"$CAPTURE\"; exit 0")
	var out, errOut bytes.Buffer
	h := restrictedHost(s, true, false, &out, &errOut)
	h.euid, h.shell = func() int { return 0 }, shell
	if got := prepare([]string{setupFlag}, h); got != 0 {
		t.Fatalf("код %d: %s", got, errOut.String())
	}
	if args, _ := s.captured(t); len(args) != 5 || args[0] != "-c" || args[1] != installScript {
		t.Errorf("оболочка получила %q", args)
	}
}

// TestCommandLineBypass: --help и --version не читают запрет и не проверяют bwrap.
func TestCommandLineBypass(t *testing.T) {
	setApp(t, "", "") // даже без вшитого имени
	for _, args := range [][]string{{"--help"}, {"-h"}, {"--version"}, {"--hidden", "--version"}} {
		h := host{
			restricted: func() bool { t.Fatalf("%v: прочитан запрет", args); return true },
			probe:      func() error { t.Fatalf("%v: запущен bwrap", args); return nil },
		}
		if got := prepare(args, h); got != 0 {
			t.Errorf("%v: код %d", args, got)
		}
	}
}

// TestNoApp: без вшитого имени приложения профиль не ставится.
func TestNoApp(t *testing.T) {
	s := newSandbox(t, "Demo.AppImage")
	s.script(t, "pkexec", captureArgs("0"))
	for _, slug := range []string{"", "Demo App", "../x"} {
		app = slug
		var out, errOut bytes.Buffer
		if got := prepare([]string{setupFlag}, restrictedHost(s, true, false, &out, &errOut)); got != 1 || !strings.Contains(errOut.String(), "-X main.app=") {
			t.Errorf("%q: код %d, stderr %q", slug, got, errOut.String())
		}
	}
	if _, installed := s.captured(t); installed {
		t.Error("профиль ставился без имени приложения")
	}
}

// TestNoAppArmor: нет файла запрета — AppArmor не мешает, вопросов нет.
func TestNoAppArmor(t *testing.T) {
	dir := t.TempDir()
	if restrictedAt(filepath.Join(dir, "нет")) {
		t.Error("отсутствующий файл считается запретом")
	}
	for value, want := range map[string]bool{"1\n": true, "0\n": false, "": false} {
		f := filepath.Join(dir, "v")
		if err := os.WriteFile(f, []byte(value), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := restrictedAt(f); got != want {
			t.Errorf("%q: %v", value, got)
		}
	}
	s := newSandbox(t, "Demo.AppImage")
	s.script(t, "zenity", captureArgs("0"))
	h := restrictedHost(s, false, false, &bytes.Buffer{}, &bytes.Buffer{})
	h.restricted = func() bool { return restrictedAt(filepath.Join(dir, "нет")) }
	if got := prepare(nil, h); got != 0 {
		t.Errorf("код %d", got)
	}
	if _, asked := s.captured(t); asked {
		t.Error("без AppArmor показан диалог")
	}
}

// TestProbeBubblewrap: проверяется именно bwrap с минимальной песочницей.
func TestProbeBubblewrap(t *testing.T) {
	want := []string{"--unshare-user", "--uid", "0", "--gid", "0", "--ro-bind", "/", "/", "--", "/bin/true"}
	denied := errors.New("bwrap: setting up uid map: Permission denied")
	for _, failure := range []error{nil, denied} {
		called := false
		err := probeBubblewrap(func(name string) (string, error) {
			if name != "bwrap" {
				t.Fatalf("ищется %s", name)
			}
			return "/usr/bin/bwrap", nil
		}, func(program string, args ...string) error {
			called = true
			if program != "/usr/bin/bwrap" || !reflect.DeepEqual(args, want) {
				t.Fatalf("запуск %s %q", program, args)
			}
			return failure
		})
		if !called || !errors.Is(err, failure) {
			t.Errorf("ошибка bwrap потеряна: %v", err)
		}
	}
	err := probeBubblewrap(func(string) (string, error) { return "", os.ErrNotExist }, func(string, ...string) error {
		t.Fatal("запуск без bwrap")
		return nil
	})
	if !errors.Is(err, os.ErrNotExist) {
		t.Errorf("нет bwrap: %v", err)
	}
}

// TestTexts: язык по локали, LC_ALL важнее LANG.
func TestTexts(t *testing.T) {
	setApp(t, "demo", "Demo")
	tests := []struct {
		env  map[string]string
		want string
	}{
		{map[string]string{"LANG": "ru_RU.UTF-8"}, "Настроить"},
		{map[string]string{"LANG": "en_US.UTF-8"}, "Set up"},
		{map[string]string{}, "Set up"},
		{map[string]string{"LC_ALL": "C", "LANG": "ru_RU.UTF-8"}, "Set up"},
		{map[string]string{"LC_MESSAGES": "ru_UA.UTF-8", "LANG": "en_US.UTF-8"}, "Настроить"},
	}
	for _, tt := range tests {
		if got := texts(func(k string) string { return tt.env[k] }).ok; got != tt.want {
			t.Errorf("%v: %q", tt.env, got)
		}
	}
	setApp(t, "demo", "")
	if m := texts(func(string) string { return "" }); !strings.Contains(m.question, "demo needs") {
		t.Errorf("без названия: %q", m.question)
	}
}

// TestAppRun: синтаксис образца и передача аргументов при обычном запуске и перезапуске.
func TestAppRun(t *testing.T) {
	if out, err := exec.Command("sh", "-n", "AppRun").CombinedOutput(); err != nil {
		t.Fatalf("sh -n AppRun: %v\n%s", err, out)
	}
	sample, err := os.ReadFile("AppRun")
	if err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat("AppRun"); err != nil || info.Mode().Perm()&0o111 == 0 {
		t.Errorf("AppRun не исполняемый: %v", err)
	}
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "usr", "libexec"), 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"AppRun":                         string(sample),
		"usr/libexec/appimage-bootstrap": "#!/bin/sh\nexit \"$BOOT_STATUS\"\n",
		"AppRun.wails":                   "#!/bin/sh\nprintf '%s\\n' wails \"$@\" > \"$CAPTURE\"\n",
		"image":                          "#!/bin/sh\nprintf '%s\\n' \"retry=$APPIMAGE_BOOTSTRAP_RETRY\" \"$@\" > \"$CAPTURE\"\n",
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, tt := range []struct {
		name, status string
		args         []string
		want         string
		fails        bool
	}{
		{"обычный запуск", "0", []string{"a b", "--hidden"}, "wails\na b\n--hidden\n", false},
		{"перезапуск после установки", "20", []string{"a b", "--hidden"}, "retry=1\na b\n--hidden\n", false},
		{"явная настройка", "0", []string{setupFlag}, "", false},
		{"отмена", "1", nil, "", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			capture := filepath.Join(dir, "capture")
			_ = os.Remove(capture)
			cmd := exec.Command(filepath.Join(dir, "AppRun"), tt.args...)
			cmd.Env = append(os.Environ(), "BOOT_STATUS="+tt.status, "APPIMAGE="+filepath.Join(dir, "image"), "CAPTURE="+capture, retryEnv+"=")
			if err := cmd.Run(); (err != nil) != tt.fails {
				t.Fatalf("ошибка %v", err)
			}
			got, _ := os.ReadFile(capture)
			if string(got) != tt.want {
				t.Errorf("%q, ждали %q", got, tt.want)
			}
		})
	}
}

// TestSandboxStaysOn: ни загрузчик, ни AppRun не отключают песочницу WebKit.
func TestSandboxStaysOn(t *testing.T) {
	for _, file := range []string{"AppRun", "main.go", "main_linux.go"} {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, bad := range []string{"WEBKIT_DISABLE_SANDBOX", "WEBKIT_FORCE_SANDBOX=0", "--no-sandbox"} {
			if strings.Contains(string(data), bad) {
				t.Errorf("%s содержит %s", file, bad)
			}
		}
	}
}
