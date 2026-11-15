package main

import (
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// app и title вшиваются при сборке под Linux: -X main.app=<слаг> -X main.title=<Название>.
// app входит в имя профиля AppArmor, title — в заголовки диалогов.
var (
	app   string
	title string
)

// hiddenFlag — запуск без окна при входе в систему (wailsx.HiddenFlag): в
// такой момент запрос пароля неуместен.
const hiddenFlag = "--hidden"

// restrictFile — действующий запрет Ubuntu на user namespaces без профиля.
const restrictFile = "/proc/sys/kernel/apparmor_restrict_unprivileged_userns"

var appSlug = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// host — всё, что подготовка берёт у системы; тесты подменяют его части.
type host struct {
	restricted func() bool  // запрет действует
	probe      func() error // песочница WebKit может создать user namespace
	euid       func() int
	shell      string // оболочка для скрипта установки: системная, не из AppImage
	stdout     io.Writer
	stderr     io.Writer
}

func run(args []string) int {
	return prepare(args, host{
		restricted: func() bool { return restrictedAt(restrictFile) },
		probe:      func() error { return probeBubblewrap(exec.LookPath, runQuiet) },
		euid:       os.Geteuid,
		shell:      "/bin/sh",
		stdout:     os.Stdout,
		stderr:     os.Stderr,
	})
}

func runQuiet(program string, args ...string) error { return exec.Command(program, args...).Run() }

// restrictedAt читает запрет без изменения sysctl. Нет файла — AppArmor
// не ограничивает user namespaces, настраивать нечего.
func restrictedAt(path string) bool {
	data, err := os.ReadFile(path)
	return err == nil && strings.TrimSpace(string(data)) == "1"
}

// probeBubblewrap запускает минимальную песочницу bubblewrap — ту же
// программу, которой WebKit создаёт свою. Проверка через clone из Go даёт
// ложный успех: Ubuntu может запретить запись uid_map самому bwrap.
func probeBubblewrap(lookPath func(string) (string, error), execute func(string, ...string) error) error {
	program, err := lookPath("bwrap")
	if err != nil {
		return fmt.Errorf("не найден bubblewrap для песочницы WebKit: %w", err)
	}
	return execute(program, "--unshare-user", "--uid", "0", "--gid", "0", "--ro-bind", "/", "/", "--", "/bin/true")
}

// commandLineOnly — команды, которые завершаются до создания окна: им
// AppArmor не мешает.
func commandLineOnly(args []string) bool {
	for _, a := range args {
		if a == "--help" || a == "-h" || a == "--version" {
			return true
		}
	}
	return false
}

// prepare решает, нужна ли настройка, и выполняет её. Коды: 0 — запускать
// приложение (или явная настройка выполнена), restart — профиль
// установлен, AppRun перезапускает образ, 1 — запуск отменён.
func prepare(args []string, h host) int {
	if commandLineOnly(args) {
		return 0
	}
	m := texts(os.Getenv)
	if !appSlug.MatchString(app) {
		fmt.Fprintln(h.stderr, "appimage-bootstrap собран без имени приложения: нужен -ldflags \"-X main.app=<слаг>\"")
		return 1
	}
	explicit := len(args) == 1 && args[0] == setupFlag
	if !explicit && (!h.restricted() || h.probe() == nil) {
		return 0
	}
	if !explicit && os.Getenv(retryEnv) == "1" {
		notify(h, m.stillDenied)
		return 1
	}
	image, err := imagePath(os.Getenv("APPIMAGE"))
	if err != nil {
		notify(h, m.noImage+": "+err.Error())
		return 1
	}
	manual := shellQuote(image) + " " + setupFlag
	if !explicit {
		if slices.Contains(args, hiddenFlag) {
			fmt.Fprintf(h.stderr, "%s: %s: %s\n", displayTitle(), m.needSetup, manual)
			return 1
		}
		zenity, err := exec.LookPath("zenity")
		if err != nil {
			fmt.Fprintf(h.stderr, "%s: %s: %s\n", displayTitle(), m.needSetup, manual)
			return 1
		}
		ask := exec.Command(zenity, "--question", "--title="+m.dialogTitle, "--no-markup",
			"--text="+m.question, "--ok-label="+m.ok, "--cancel-label="+m.cancel)
		if ask.Run() != nil {
			return 1
		}
	}

	name, body := profile(image)
	var cmd *exec.Cmd
	if h.euid() == 0 {
		cmd = exec.Command(h.shell, "-c", installScript, "appimage-bootstrap", name, body)
	} else {
		pkexec, err := exec.LookPath("pkexec")
		if err != nil {
			notify(h, m.noPkexec+": sudo "+manual)
			return 1
		}
		cmd = exec.Command(pkexec, h.shell, "-c", installScript, "appimage-bootstrap", name, body)
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, h.stdout, h.stderr
	if err := cmd.Run(); err != nil {
		notify(h, m.failed)
		return 1
	}
	if explicit {
		fmt.Fprintln(h.stdout, m.configured)
		return 0
	}
	return restart
}

// notify пишет ошибку в stderr и, если есть системный zenity, показывает
// её окном: окружение GTK из AppImage ещё не задано.
func notify(h host, text string) {
	fmt.Fprintf(h.stderr, "%s: %s\n", displayTitle(), text)
	if zenity, err := exec.LookPath("zenity"); err == nil {
		_ = exec.Command(zenity, "--error", "--title="+displayTitle(), "--no-markup", "--text="+text).Run()
	}
}

func displayTitle() string {
	if title != "" {
		return title
	}
	return app
}

// imagePath разрешает ссылки до постоянного пути AppImage и проверяет
// сигнатуру типа 2: профиль не должен привязаться к временной точке FUSE
// или к чужому файлу.
func imagePath(raw string) (string, error) {
	if raw == "" {
		return "", fmt.Errorf("нет переменной APPIMAGE: запустите сам файл AppImage")
	}
	path, err := filepath.EvalSymlinks(raw)
	if err != nil {
		return "", err
	}
	if path, err = filepath.Abs(path); err != nil {
		return "", err
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	header := make([]byte, 11)
	if _, err := f.ReadAt(header, 0); err != nil || string(header[:4]) != "\x7fELF" || string(header[8:11]) != "AI\x02" {
		return "", fmt.Errorf("файл не AppImage типа 2: %s", path)
	}
	return path, nil
}

// profile — имя и текст профиля AppArmor для одного файла AppImage. Путь
// записывается побайтно: пробелы, шаблоны AARE и @{переменные} в имени
// файла не должны расширить разрешение на другие файлы.
func profile(image string) (name, body string) {
	sum := sha256.Sum256([]byte(image))
	name = fmt.Sprintf("%s-appimage-%x", app, sum[:])
	var path strings.Builder
	for _, c := range []byte(image) {
		if c == '/' || c == '.' || c == '-' || c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' {
			path.WriteByte(c)
		} else {
			fmt.Fprintf(&path, `\x%02x`, c)
		}
	}
	body = fmt.Sprintf(`# Allows user namespaces for one AppImage file of %s (appimage-bootstrap).
# The system AppArmor policy and the WebKit sandbox stay enabled.
abi <abi/4.0>,
profile %s "%s" flags=(unconfined) {
  userns,
}
`, app, name, path.String())
	return name, body
}

// installScript ставит профиль от root. Только системные программы: root
// не читает файлы из пользовательской точки FUSE. Имя и текст профиля
// приходят аргументами, а не подставляются в код.
const installScript = `set -eu
name=$1
case "$name" in *-appimage-*) ;; *) exit 1 ;; esac
prefix=${name%-appimage-*}
suffix=${name##*-appimage-}
case "$prefix" in ''|-*|*-|*[!a-z0-9-]*) exit 1 ;; esac
case "$suffix" in ''|*[!0-9a-f]*) exit 1 ;; esac
[ "${#suffix}" -eq 64 ]
[ "$(id -u)" -eq 0 ]
parser=/sbin/apparmor_parser
[ -x "$parser" ] || parser=/usr/sbin/apparmor_parser
umask 022
tmp=$(mktemp /etc/apparmor.d/.appimage-bootstrap.XXXXXX)
trap 'rm -f "$tmp"' EXIT HUP INT TERM
printf '%s' "$2" > "$tmp"
chmod 644 "$tmp"
"$parser" -r "$tmp"
mv -f "$tmp" "/etc/apparmor.d/$name"
`

// shellQuote — путь для команды в POSIX-оболочке.
func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// messages — тексты для пользователя. Загрузчик работает до приложения и
// его настроек, поэтому язык берётся из локали: ru — русский, иначе
// английский.
type messages struct {
	dialogTitle, question, ok, cancel                 string
	needSetup, stillDenied, noImage, noPkexec, failed string
	configured                                        string
}

func texts(getenv func(string) string) messages {
	t := displayTitle()
	for _, k := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		v := getenv(k)
		if v == "" {
			continue
		}
		if strings.HasPrefix(strings.ToLower(v), "ru") {
			return messages{
				dialogTitle: "Запуск " + t,
				question:    "Ubuntu запрещает песочнице WebKit создавать user namespaces. Для запуска " + t + " нужен профиль AppArmor только для этого файла AppImage. Система попросит пароль администратора. Настроить запуск?",
				ok:          "Настроить",
				cancel:      "Отмена",
				needSetup:   "нужен профиль AppArmor; выполните",
				stillDenied: "после настройки AppArmor user namespaces всё ещё недоступны. Запуск отменён; проверьте ограничения системы.",
				noImage:     "не удалось настроить запуск",
				noPkexec:    "нет pkexec для установки профиля AppArmor; выполните",
				failed:      "настройка AppArmor не выполнена. Запуск отменён; запустите AppImage снова для новой попытки.",
				configured:  "Профиль AppArmor настроен. Запустите " + t + " обычным способом.",
			}
		}
		break
	}
	return messages{
		dialogTitle: "Starting " + t,
		question:    "Ubuntu does not allow the WebKit sandbox to create user namespaces. " + t + " needs an AppArmor profile for this AppImage file only. The system will ask for an administrator password. Set it up?",
		ok:          "Set up",
		cancel:      "Cancel",
		needSetup:   "an AppArmor profile is required; run",
		stillDenied: "user namespaces are still unavailable after the AppArmor setup. Start cancelled; check the system restrictions.",
		noImage:     "cannot set up the start",
		noPkexec:    "pkexec is not available to install the AppArmor profile; run",
		failed:      "the AppArmor setup did not complete. Start cancelled; run the AppImage again to retry.",
		configured:  "The AppArmor profile is set up. Start " + t + " as usual.",
	}
}
