// Command appimage-bootstrap готовит AppArmor до запуска приложения из AppImage, чтобы песочница WebKit могла создать user namespaces.
//
// На Ubuntu 23.10 и новее AppArmor запрещает user namespaces программам без
// профиля, и окно приложения на WebKitGTK падает при старте без понятной
// ошибки. AppRun запускает эту программу до приложения: если запрет
// действует, она спрашивает согласия, ставит через pkexec профиль только
// для этого файла AppImage и просит AppRun перезапустить образ. Песочница
// WebKit не отключается ни при каком исходе.
//
// Сборка — только Linux, без CGO, с именем приложения:
//
//	CGO_ENABLED=0 GOOS=linux go build -trimpath \
//	  -ldflags "-s -w -X main.app=<слаг> -X main.title=<Название>" \
//	  -o AppDir/usr/libexec/appimage-bootstrap ./cmd/appimage-bootstrap
//
// Как встроить в AppImage и договор с AppRun — в README.md рядом.
package main

import "os"

// app и title вшиваются при сборке: -X main.app=<слаг> -X main.title=<Название>.
// app входит в имя профиля AppArmor, title — в заголовки диалогов.
var (
	app   string
	title string
)

// Договор с AppRun: флаг явной настройки, код «профиль установлен,
// перезапустить» и переменная, которой AppRun отмечает перезапуск.
const (
	setupFlag = "--setup-apparmor"
	restart   = 20
	retryEnv  = "APPIMAGE_BOOTSTRAP_RETRY"
)

func main() { os.Exit(run(os.Args[1:])) }
