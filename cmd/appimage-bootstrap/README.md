# appimage-bootstrap

Загрузчик AppImage для приложений на Wails 3: до запуска окна проверяет, может ли песочница WebKit создать user namespaces, и при запрете AppArmor ставит профиль только для этого файла AppImage.

## Зачем

На Ubuntu 23.10 и новее `kernel.apparmor_restrict_unprivileged_userns=1`: программе без профиля AppArmor запрещено создавать user namespaces. WebKitGTK создаёт их для своей песочницы через bubblewrap, поэтому приложение из AppImage падает при старте внутри WebKit без понятной ошибки. Пакеты deb и rpm такой проблемы не имеют: их профиль ставит система пакетов.

## Что делает

1. `--help`, `-h` и `--version` пропускает без проверок: окно им не нужно.
2. Читает `/proc/sys/kernel/apparmor_restrict_unprivileged_userns`. Нет файла или запрета нет — запуск без вопросов.
3. Запускает минимальную песочницу `bwrap`. Получилось — профиль уже есть, запуск без вопросов.
4. Иначе спрашивает согласия окном `zenity`. Профиль `<слаг>-appimage-<sha256 пути>` относится к пути самого файла AppImage, а не к точке монтирования, и ставится через `pkexec` системным `apparmor_parser` в `/etc/apparmor.d/`.
5. Возвращает код 20: AppRun запускает образ заново, уже под профилем.

Песочница WebKit не отключается ни при каком исходе. Без `zenity`, при запуске с `--hidden` (автозапуск) и после неудачного повтора вопрос не задаётся: в stderr печатается команда для ручной настройки. Без `pkexec` печатается та же команда через `sudo`; под root профиль ставится без `pkexec`. Тексты — по-русски при локали `ru*`, иначе по-английски.

`<AppImage> --setup-apparmor` только ставит профиль и завершается.

## Сборка

Только Linux, без CGO. Слаг входит в имя профиля, название — в заголовки окон:

```sh
CGO_ENABLED=0 GOOS=linux go build -trimpath -buildvcs=false \
  -ldflags "-s -w -X main.app=<слаг> -X main.title=<Название>" \
  -o <AppDir>/usr/libexec/appimage-bootstrap \
  github.com/yarkovaleksei/go-desktop-kit/cmd/appimage-bootstrap
```

Проект, подключивший kit, может вызвать сборку пакета модуля по пути импорта, как выше, или добавить его директивой `tool` в `go.mod`.

## Встраивание в AppImage

Wails создаёт AppDir со своим `AppRun`. После этого проект:

1. Переименовывает `AppRun` из AppDir в `AppRun.wails`.
2. Собирает загрузчик в `usr/libexec/appimage-bootstrap` внутри AppDir (команда выше).
3. Кладёт образец [AppRun](AppRun) вместо прежнего `AppRun`, с правами 0755.
4. Упаковывает AppDir заново: `linuxdeploy --appdir <AppDir> --custom-apprun <AppRun> --output appimage` или `appimagetool <AppDir>`.

Договор с `AppRun`: код 0 — запускать `AppRun.wails`, код 20 — `exec "$APPIMAGE"` с теми же аргументами и `APPIMAGE_BOOTSTRAP_RETRY=1`, прочие коды — выйти с ними. Менять код 20 и имя переменной можно только вместе с `AppRun`.

## Проверка

Тесты (`go test ./cmd/appimage-bootstrap`) подменяют `zenity`, `pkexec`, оболочку установки и проверки системы: настоящий профиль не ставится и окна не показываются. Если в системе есть `apparmor_parser`, тест компилирует сгенерированный профиль с `-Q`, не загружая его в ядро.
