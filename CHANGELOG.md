# Изменения

Формат: разделы по версиям, новые сверху. До `v1.0.0` несовместимое изменение API поднимает minor и описывается здесь.

## v0.1.2

Обновлён README. Go API и поведение пакетов прежние.

## v0.1.1

Исправление `wailsx` для Linux. Вручную проверено на Linux (X11, GNOME, три монитора); на Windows и macOS проверки запускает job CI `check`.

### Исправлено

- `wailsx.RestoreWindow` и `TrackWindow` на Linux (GTK 4): размер, положение и разворот главного окна ставятся ещё раз, когда окно показано и экраны известны; результат перепроверяется и при отказе ставится снова. Без сохранённого состояния окно получает размер по умолчанию и встаёт по центру. Положение поправляется на высоту заголовка: `SetPosition` ставит внешний угол окна, а `Bounds` отдаёт угол содержимого, и без поправки окно сползало вниз при каждом запуске. Пока окно разворачивается при запуске, `TrackWindow` не запоминает промежуточные границы. API не изменился: `TrackWindow` доводит работу `RestoreWindow` с тем же путём файла. Снимает оба ограничения `v0.1.0`.

## v0.1.0

Первая версия: пакеты основы, системы, обновления, инструменты выпуска и связка с Wails v3.0.0. Вручную проверено на Linux; под Windows проходит `go vet`. На Windows и macOS проверки запускает job CI `check`.

### Добавлено

- `apperr` — ошибка с кодом и параметрами; `MarshalJSON` отдаёт только `code` и `params`.
- `wire` — `Fill` и `Done`: глубокая копия ответа, в которой nil-срезы и nil-словари заменены пустыми.
- `appdirs` — `Resolve`: каталоги настроек, данных, кэша и журнала для Linux, macOS и Windows; переопределения `<PREFIX>_HOME`, `<PREFIX>_CONFIG_DIR`, `<PREFIX>_DATA_DIR`, `<PREFIX>_CACHE_DIR`.
- `atomicfile` — `WriteFile`, `WriteJSON`, `MarshalJSON`, `ReadJSON`; на Windows — повтор замены занятого файла и `ErrBusy`.
- `settings` — `Store[T]` с версией формата; испорченный файл или файл более новой версии не перезаписывается (`ErrBroken`, `ErrNewerVersion`).
- `smoke` — `Result` и `Report`: отчёт проверки запуска, первый исход побеждает.
- `autostart` — автозапуск на Linux по XDG, `Executable` с учётом `APPIMAGE`.
- `windowstate` — `Load`, `Save` и `Usable` для размера и положения окна.
- `procrun` — `Exec` (Runner): запуск без shell с таймаутом (`ErrTimeout`), отменой (`ErrCanceled`), захватом хвоста вывода и завершением дерева процессов; на Linux программа завершается вместе с приложением, на Windows — объект задания и запуск без окна консоли. `Logged` пишет запуски в slog через `redact`. `Spawn` — запуск вне привязки к приложению с коротким ожиданием быстрой ошибки; `StartDetached`, `KillTree`.
- `opener` — `Open`, `Reveal`, `URL` (только `http` и `https`), `Terminal`, `NearestDir`; запуск через `procrun.Spawn`, окружение без переменных AppImage и каталогов `$APPDIR`.
- `applog` — `Open`, `Logger`, `Recent`, `PreviousCrash`, `Close`: журнал с ротацией по размеру, права 0700/0600, маркер сеанса `session.json`.
- `updater` — `Naming` (имена вложений, `DetectFormat`), `Newer`, `ParseSums`, `Client.Latest` и `Manager` (`Check`, `Download`, `Cancel`, `Install`, `Close`): обновление через GitHub Releases для deb, rpm, Arch, AppImage, dmg, NSIS и переносимого exe; сверка SHA-256 с файлом сумм и `digest`, только хосты GitHub, замена AppImage с перезапуском на Linux. `Formats` и `Format.GOOS` — список форматов и система формата. Итоговый статус операции приходит в `OnChange`, когда Manager уже свободен: из обработчика можно сразу начать следующую операцию.
- `release` и `cmd/relkit` — `Collect`: собранные пакеты системы под именами из `updater.Naming` и `SHA256SUMS-<os>.txt` в формате `sha256sum`; `Names` — полный состав выпуска. `Plan` — состояние перед выпуском только на чтение; `Verify` — сверка вложений выпуска с полным составом по `digest` из GitHub API без скачивания пакетов; `Promote` — публикация черновика как latest между двумя сверками. GitHub — через `gh`, Git — через `git`. Команды `relkit collect`, `names`, `plan`, `verify`, `promote`.
- `wailsx` — `UpdatesService` (`Status`, `Check` со сроком 20 с, `Download` в фоне со сроком 30 мин, `Cancel`, `Install`, `ServiceShutdown`) над `updater.Manager`; событие `update:status` с типом `updater.Status`; после установщика и замены AppImage приложение выходит через 300 мс. `Emit` — событие во все окна; `Opener` — действия системы для `updater`: выделение файла средствами Wails, установщик вне привязки к приложению.
- `wailsx` — рабочий стол: `SetupTray` и `Tray.Refresh` (значок, меню, прятанье окна при закрытии по `HideOnClose`; без трея закрытие завершает приложение), `TrayAvailable`, `HiddenFlag` и `StartHidden`, `SingleInstance` с идентификатором по каталогу настроек, `Notifier`, `Autostart` (Linux — XDG, Windows и macOS — Wails, аргумент `--hidden`), `RestoreWindow` и `TrackWindow` поверх `windowstate`: границы окна перечитываются при закрытии и выходе, `TrackWindow` вызывается до `SetupTray`.
- `cmd/appimage-bootstrap` — загрузчик AppImage: при запрете AppArmor на user namespaces спрашивает согласия и ставит через `pkexec` профиль только для этого файла AppImage, код 20 — перезапуск; образец `AppRun`. Имя приложения и название вшиваются `-ldflags -X`. Песочница WebKit не отключается.

### Известные ограничения

- `wailsx.RestoreWindow` на Linux не восстанавливает главное окно: до `App.Run` Wails не знает экранов, и сохранённые границы отвергаются. Сохраняет их `TrackWindow` верно.
- На Linux (GTK 4) Wails v3.0.0 непостоянно применяет начальные `Width` и `Height` и не применяет `StartState: WindowStateMaximised`.
