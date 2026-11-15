package updater

import "strings"

// Format — формат пакета, из которого установлена сборка. Он известен из
// сборки, а не угадывается по окружению: по одному бинарю не отличить deb
// от rpm, а переменную APPIMAGE наследуют дочерние процессы чужих AppImage.
type Format string

const (
	FormatNone     Format = "" // сборка из исходников: обновление недоступно
	FormatDeb      Format = "deb"
	FormatRPM      Format = "rpm"
	FormatArch     Format = "arch"
	FormatAppImage Format = "appimage"
	FormatDMG      Format = "dmg"
	FormatNSIS     Format = "nsis"
	FormatExe      Format = "exe" // переносимый exe без установщика
)

// formats — все известные форматы в порядке выпуска.
var formats = []Format{FormatDeb, FormatRPM, FormatArch, FormatAppImage, FormatDMG, FormatNSIS, FormatExe}

// parseFormat принимает метку формата; неизвестная метка — FormatNone.
func parseFormat(s string) Format {
	for _, f := range formats {
		if string(f) == s {
			return f
		}
	}
	return FormatNone
}

// Formats — все известные форматы в порядке выпуска (D-023).
func Formats() []Format { return append([]Format(nil), formats...) }

// GOOS — система, для которой собирается пакет формата f (значение
// runtime.GOOS); пусто для FormatNone и неизвестного формата.
func (f Format) GOOS() string {
	switch f {
	case FormatDeb, FormatRPM, FormatArch, FormatAppImage:
		return "linux"
	case FormatDMG:
		return "darwin"
	case FormatNSIS, FormatExe:
		return "windows"
	}
	return ""
}

// Install — как ставится скачанный пакет. Код уходит во фронтенд, подсказку
// для человека собирает он.
type Install string

const (
	// InstallCommand — пакет ставит пользователь командой с правами root:
	// приложение показывает папку с файлом и готовую команду.
	InstallCommand Install = "command"
	// InstallOpen — пакет открывается системой (.dmg в Finder).
	InstallOpen Install = "open"
	// InstallRun — запускается установщик, приложение закрывается.
	InstallRun Install = "run"
	// InstallReplace — файл AppImage заменяется новым, приложение перезапускается.
	InstallReplace Install = "replace"
	// InstallReveal — приложение показывает папку с файлом, замену делает
	// пользователь: запущенный exe Windows заменить нельзя.
	InstallReveal Install = "reveal"
)

// install — способ установки формата f и, для InstallCommand, команда без
// пути к пакету.
func (f Format) install() (Install, string) {
	switch f {
	case FormatDeb:
		return InstallCommand, "sudo apt install"
	case FormatRPM:
		return InstallCommand, "sudo dnf install"
	case FormatArch:
		return InstallCommand, "sudo pacman -U"
	case FormatAppImage:
		return InstallReplace, ""
	case FormatDMG:
		return InstallOpen, ""
	case FormatNSIS:
		return InstallRun, ""
	case FormatExe:
		return InstallReveal, ""
	}
	return "", ""
}

// Naming — единственный источник имён вложений выпуска. Под этими же именами
// пакеты выкладывает и сверяет выпуск: меняются они только вместе.
type Naming struct {
	App string // имя приложения в именах файлов: строчные латинские буквы, цифры, дефис
}

// Asset — имя пакета формата f для версии X.Y.Z (без «v»). ok=false для
// FormatNone, неизвестного формата и пустого имени приложения.
func (n Naming) Asset(version string, f Format) (name string, ok bool) {
	if n.App == "" {
		return "", false
	}
	a, v := n.App, version
	switch f {
	case FormatDeb:
		return a + "_" + v + "_amd64.deb", true
	case FormatRPM:
		return a + "-" + v + ".x86_64.rpm", true
	case FormatArch:
		return a + "-" + v + "-x86_64.pkg.tar.zst", true
	case FormatAppImage:
		return a + "-" + v + "-x86_64.AppImage", true
	case FormatDMG:
		return a + "-" + v + "-macos-universal.dmg", true
	case FormatNSIS:
		return a + "-" + v + "-windows-amd64-setup.exe", true
	case FormatExe:
		return a + "-" + v + "-windows-amd64.exe", true
	}
	return "", false
}

// sumsFiles — файлы сумм по системам в порядке выпуска.
var sumsFiles = []struct{ goos, name string }{
	{"linux", "SHA256SUMS-linux.txt"},
	{"darwin", "SHA256SUMS-macos.txt"},
	{"windows", "SHA256SUMS-windows.txt"},
}

// Sums — файл сумм выпуска, в котором лежит сумма пакета формата f; пусто
// для FormatNone и неизвестного формата.
func (n Naming) Sums(f Format) string {
	for _, s := range sumsFiles {
		if s.goos == f.GOOS() {
			return s.name
		}
	}
	return ""
}

// Marker — файл, в который пакет Linux кладёт свой формат: deb, rpm и пакет
// Arch несут один и тот же бинарь.
func (n Naming) Marker() string {
	return "/usr/share/" + n.App + "/package-format"
}

// binary — куда пакеты Linux ставят исполняемый файл.
func (n Naming) binary() string {
	return "/usr/bin/" + n.App
}

// All — полный состав выпуска версии version из пакетов formats: сначала
// пакеты в порядке formats, затем файлы сумм затронутых систем в порядке
// linux, macos, windows. Повторы и неизвестные форматы пропускаются.
func (n Naming) All(version string, formats []Format) []string {
	var out []string
	seen := map[Format]bool{}
	systems := map[string]bool{}
	for _, f := range formats {
		name, ok := n.Asset(version, f)
		if !ok || seen[f] {
			continue
		}
		seen[f] = true
		systems[f.GOOS()] = true
		out = append(out, name)
	}
	for _, s := range sumsFiles {
		if systems[s.goos] {
			out = append(out, s.name)
		}
	}
	return out
}

// DetectFormat — формат этой сборки (D-047).
//
// built — метка, вшитая при сборке (-X …=dmg). Метка чужой системы и
// неизвестная метка дают FormatNone. Метка appimage действует только при
// непустом appImage — значении APPIMAGE, которое задаёт среда запуска
// AppImage: распакованный AppImage обновлять нечем.
//
// Без вшитой метки на Linux формат читается функцией read из Naming.Marker,
// и только у бинаря из /usr/bin/<app>: собранный из исходников рядом с
// установленным пакетом не должен считать себя пакетом. В метке допустимы
// только deb, rpm и arch.
func (n Naming) DetectFormat(built, goos, exe, appImage string, read func(string) ([]byte, error)) Format {
	if n.App == "" {
		return FormatNone
	}
	if built != "" {
		f := parseFormat(built)
		switch {
		case f == FormatNone || f.GOOS() != goos:
			return FormatNone
		case f == FormatAppImage && appImage == "":
			return FormatNone
		}
		return f
	}
	if goos != "linux" || exe != n.binary() {
		return FormatNone
	}
	data, err := read(n.Marker())
	if err != nil {
		return FormatNone
	}
	switch f := parseFormat(strings.TrimSpace(string(data))); f {
	case FormatDeb, FormatRPM, FormatArch:
		return f
	}
	return FormatNone
}
