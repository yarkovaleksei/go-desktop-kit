# go-desktop-kit

Общие Go-пакеты для десктоп-приложений на [Wails 3](https://v3.wails.io/). Код, который иначе пишется заново в каждом проекте: каталоги приложения по ОС, атомарная запись файлов, настройки, журнал с ротацией, запуск внешних программ, обновление через GitHub Releases, карта кода и инструмент выпуска.

Зависимости пакетов — только стандартная библиотека и `golang.org/x/sys`. Исключение — `wailsx`: только он импортирует Wails v3 и D-Bus (`godbus`), остальные пакеты можно использовать и без Wails.

## Пакеты

Текущая версия — `v0.1.0`, что в неё вошло — в [CHANGELOG.md](CHANGELOG.md). До `v1.0.0` несовместимое изменение API поднимает minor.

| Пакет | Назначение | Статус |
| --- | --- | --- |
| `appdirs` | Каталоги настроек, данных, кэша и журнала по ОС с переопределением через окружение | готов |
| `atomicfile` | Атомарная запись файлов и JSON, чтение JSON с отличием «нет файла» от «испорчен» | готов |
| `settings` | Хранилище настроек в JSON с версией формата и защитой от испорченного файла | готов |
| `apperr` | Ошибка для фронтенда: код и параметры без текста | готов |
| `wire` | Подготовка ответов к TS-контракту: nil-срезы и словари → `[]` и `{}` | готов |
| `smoke` | Отчёт проверки запуска: первый исход побеждает | готов |
| `autostart` | Запуск при входе в систему на Linux (XDG) | готов |
| `windowstate` | Размер и положение окна между запусками, проверка по текущим экранам | готов |
| `applog` | Журнал в файл с ротацией, последние предупреждения, признак сбоя прошлого сеанса | готов |
| `opener` | Открыть файл, папку, адрес `http`/`https`, терминал; окружение без следов AppImage | готов |
| `procrun` | Запуск внешних программ без shell: таймаут, отмена, завершение дерева процессов, отвязанный запуск | готов |
| `updater` | Обновление через GitHub Releases: проверка, скачивание со сверкой SHA-256, установка по формату пакета | готов |
| `repodocs` | Карта кода и проверка документов: ссылки, якоря, пути, задачи Taskfile, скрипты yarn | готов |
| `release`, `cmd/relkit` | Инструмент выпуска: сбор пакетов под именами `updater.Naming`, файлы сумм, план, сверка и публикация выпуска | готов |
| `cmd/appimage-bootstrap` | Загрузчик AppImage: профиль AppArmor для песочницы WebKit до запуска окна, образец `AppRun` ([описание](cmd/appimage-bootstrap/README.md)) | готов |
| `wailsx` | Связка с Wails v3: `UpdatesService` и событие `update:status` для `updater`, `Emit`, `Opener`; трей и работа в фоне, один экземпляр, уведомления ОС, автозапуск, размер и положение окна | готов; восстановление окна на Linux не работает ([ограничения](CHANGELOG.md#известные-ограничения)) |

## updater

Обновление по явному действию пользователя: `Manager.Check` находит последний выпуск репозитория, `Download` скачивает пакет того формата, из которого установлена сборка, и сверяет его, `Install` ставит пакет средствами системы. Пример подключения — в комментарии пакета (`go doc ./updater`).

### Имена вложений

Все имена задаёт `updater.Naming`; выпуск обязан выкладывать пакеты под ними. `<app>` — `Naming.App`, `<v>` — версия без `v`.

| Формат | Пакет | Файл сумм | Установка |
| --- | --- | --- | --- |
| `deb` | `<app>_<v>_amd64.deb` | `SHA256SUMS-linux.txt` | `command`: папка с файлом и `sudo apt install <путь>` |
| `rpm` | `<app>-<v>.x86_64.rpm` | `SHA256SUMS-linux.txt` | `command`: `sudo dnf install <путь>` |
| `arch` | `<app>-<v>-x86_64.pkg.tar.zst` | `SHA256SUMS-linux.txt` | `command`: `sudo pacman -U <путь>` |
| `appimage` | `<app>-<v>-x86_64.AppImage` | `SHA256SUMS-linux.txt` | `replace`: замена файла и перезапуск после выхода |
| `dmg` | `<app>-<v>-macos-universal.dmg` | `SHA256SUMS-macos.txt` | `open`: образ открывается в Finder |
| `nsis` | `<app>-<v>-windows-amd64-setup.exe` | `SHA256SUMS-windows.txt` | `run`: запуск установщика, приложение выходит |
| `exe` | `<app>-<v>-windows-amd64.exe` | `SHA256SUMS-windows.txt` | `reveal`: папка с файлом, замену делает пользователь |

Пакеты Linux кладут формат в `/usr/share/<app>/package-format` (`Naming.Marker`), остальные получают его при сборке. AppImage считается установленным только при вшитой метке `appimage` и непустом `APPIMAGE`.

### Коды ошибок

Ошибки — `*apperr.Error`, в `Status.Error` — `Failure` с тем же кодом и параметрами. Текст для человека собирает фронтенд.

| Код | Когда | Параметры |
| --- | --- | --- |
| `update.no-release` | Выпуска нет (404), черновик, пререлиз, тег не `vX.Y.Z` | `reason`: `not-found`, `draft`, `prerelease`, `tag` |
| `update.rate-limited` | GitHub ответил 403 или 429 | `status` |
| `update.http` | Другой ответ кроме 200 | `status` |
| `update.bad-release` | Ответ API не JSON или больше 1 МиБ; адрес вложения не по тегу; размер вложения не больше нуля | `reason`: `json`, `too-large`, `asset-url`, `asset-size`; `asset` |
| `update.host` | Адрес или перенаправление не `https` или ведёт не на хост GitHub | `host` |
| `update.network` | Сеть недоступна, срок вышел, больше пяти перенаправлений | `reason`: `timeout`, `redirects` |
| `update.size` | Вложение больше 2 ГиБ, тело больше заявленного, файл короче заявленного | `reason`: `too-large`, `short` |
| `update.write` | Не удалось записать в каталог загрузок | `reason`: `no-dir` |
| `update.mismatch` | Сумма пакета не совпала с файлом сумм или `digest`; готовый файл изменён или удалён | `package`; `reason`: `sum`, `digest`, `changed`, `missing` |
| `update.no-sums` | В выпуске нет файла сумм или в нём нет записи пакета | `file`; `reason`: `missing`, `entry` |
| `update.no-package` | В новом выпуске нет пакета своего формата | `version`, `package` |
| `update.launch` | Система не открыла пакет; AppImage не заменён или не перезапущен | `reason`: `no-appimage`, `replace`, `relaunch`, `unsupported` |
| `update.not-ready` | `Install` без скачанного пакета или во время другой операции | — |
| `update.canceled` | Операцию прервали `Cancel` или `Close` | — |

### Чего пакет не делает

- Не ставит пакеты deb, rpm и Arch: показывает файл и команду с `sudo`, выполняет её пользователь.
- Не проверяет подпись пакетов. Сумма SHA-256 берётся из файла сумм того же выпуска и сверяется с `digest` GitHub: доверие — к владельцу репозитория.
- Не использует токены GitHub, не предлагает пререлизы и не откатывает версию.
- Не проверяет обновления сам по расписанию и не держит фоновых горутин: когда проверять и как показывать статус, решает вызывающий (`wailsx`).

## relkit

Инструмент выпуска: собирает пакеты под именами из `updater.Naming`, показывает состояние перед выпуском, сверяет вложения выпуска на GitHub и публикует черновик. Логика — в пакете `release`, команда только разбирает флаги.

### Подключение

Проект добавляет инструмент директивой `tool` в свой `go.mod`:

```bash
go get -tool github.com/yarkovaleksei/go-desktop-kit/cmd/relkit@latest
```

и вызывает его как `go tool relkit <команда>`. Версия инструмента — версия модуля kit в `go.mod`, отдельной установки нет. Команды `plan`, `verify` и `promote` ходят в GitHub через [GitHub CLI](https://cli.github.com/): нужен `gh` с выполненным входом (`gh auth login`); токены relkit не читает. `plan` ещё запускает `git`.

### Команды

Список команд — `go tool relkit -help`, флаги команды — `go tool relkit <команда> -help`.

| Команда | Что делает | Флаги |
| --- | --- | --- |
| `collect` | Находит в каталоге сборки пакеты одной системы, копирует их под именами `updater.Naming` и пишет `SHA256SUMS-<os>.txt` в формате `sha256sum` | `-app`, `-os` (`linux`, `darwin`, `windows`), `-version`, `-formats` (по умолчанию все форматы системы), `-from` (`bin`), `-to` (`dist`) |
| `names` | Печатает полный состав выпуска: пакеты и файлы сумм — для README, сайта и тестов согласованности | `-app`, `-version`, `-formats` (по умолчанию все семь) |
| `plan` | Только читает: ветка и чистота дерева, совпадает ли HEAD с веткой на сервере, прежний опубликованный выпуск и коммиты с него, последний запуск workflow проверок на HEAD, черновики, следующий patch | `-repo`, `-workflow` (`check`), `-dir` (`.`) |
| `verify` | Сверяет вложения выпуска `v<версия>` с полным составом по метаданным GitHub API, пакеты не скачивает | `-app`, `-repo`, `-version`, `-formats` |
| `promote` | `verify`, затем `gh release edit --draft=false --latest`, затем снова `verify` | как у `verify` |

Версия везде — `X.Y.Z` без `v`, репозиторий — `owner/name`. Код выхода: 0 — успех, 1 — ошибка или непройденная сверка, 2 — неверные аргументы.

`collect` узнаёт пакет по имени файла в `-from`, без подкаталогов: `*.deb`, `*.rpm`, `*.pkg.tar.zst`, `*.AppImage`, `*.dmg`, установщик NSIS — `*-installer.exe` или `*-setup.exe`, переносимый exe — прочие `*.exe`. Каждого формата должно быть ровно по одному файлу; файл, уже носящий имя из `Naming`, не мешает, поэтому `-to` может совпадать с `-from`. Пока не найдены все пакеты, ничего не пишется; повторный запуск даёт тот же результат.

`verify` проверяет у каждого файла состава: файл есть, `state` — `uploaded`, есть `digest` SHA-256; `digest` пакета равен сумме из файла сумм его системы, `digest` файла сумм — его содержимому (файлы сумм — единственное, что скачивается); лишних файлов нет; выпуск не пререлиз; у опубликованного выпуска адрес файла — адрес по тегу, другой `updater` отвергнет.

### Порядок выпуска

relkit не создаёт выпуск и не загружает файлы: это делает workflow выпуска через `gh release create --draft` и `gh release upload`. Порядок:

1. `relkit plan` — дерево чистое, HEAD отправлен, проверки на нём зелёные; выбрать версию.
2. Тег `v<версия>`; workflow выпуска на каждой системе собирает пакеты и выполняет `relkit collect`, затем загружает `dist/*` в черновик.
3. `relkit verify` — черновик полный и сверен.
4. `relkit promote` — черновик опубликован как latest и сверен ещё раз.

Задачи проекта — например, так:

```yaml
vars:
  APP: desktop-app
  REPO: owner/desktop-app
  FORMATS: deb,rpm,arch,appimage,dmg,nsis,exe

tasks:
  release:plan:
    cmds:
      - go tool relkit plan -repo {{.REPO}}
  release:verify:
    cmds:
      - go tool relkit verify -app {{.APP}} -repo {{.REPO}} -version {{.VERSION}} -formats {{.FORMATS}}
  release:promote:
    cmds:
      - go tool relkit promote -app {{.APP}} -repo {{.REPO}} -version {{.VERSION}} -formats {{.FORMATS}}
```

## repodocs

Карта кода и проверка документов для проекта-потребителя. `RenderCodeMap` и `CheckCodeMap` строят и сверяют карту `docs/code-map.md`: раздел на область, её документы, таблицы пакетов и страниц с назначением из первого предложения комментария `// Package` и JSDoc компонента страницы. Каждый Go-пакет и каждая страница обязаны быть ровно в одной области. `CheckDocs` находит в Markdown битые относительные ссылки и якоря, несуществующие пути в обратных кавычках, задачи `wails3 task <имя>`, которых нет в `Taskfile.yml` с учётом `includes`, и скрипты `yarn <скрипт>`, которых нет в `frontend/package.json`. Подробности и все поля `Config` — `go doc ./repodocs`.

Проект держит таблицу областей в `internal/repodocs/areas.go`:

```go
// Package repodocs хранит таблицу областей карты кода проекта.
package repodocs

import kitdocs "github.com/yarkovaleksei/go-desktop-kit/repodocs"

var Areas = []kitdocs.Area{
	{
		Title:    "Точка входа и граница Wails",
		Docs:     []string{"docs/development.md#точка-входа"},
		Packages: []string{".", "internal/app"},
	},
	{
		Title: "Интерфейс: страницы",
		Docs:  []string{"docs/ui.md"},
		Pages: []string{"HomePage", "SettingsPage"},
		Paths: []string{"frontend/src/components"},
	},
}
```

и проверяет карту и документы тестом рядом, `internal/repodocs/repodocs_test.go`:

```go
package repodocs

import (
	"flag"
	"os"
	"path/filepath"
	"testing"

	kitdocs "github.com/yarkovaleksei/go-desktop-kit/repodocs"
)

var update = flag.Bool("update", false, "перезаписать docs/code-map.md")

const root = "../.."

func config() kitdocs.Config {
	return kitdocs.Config{
		Root:       root,
		Areas:      Areas,
		PagesDir:   "frontend/src/pages",
		MapCommand: "wails3 task docs:map",
		SkipDirs:   []string{"frontend/dist", "frontend/bindings", "bin"},
	}
}

func TestCodeMap(t *testing.T) {
	if *update {
		text, err := kitdocs.RenderCodeMap(config())
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "docs", "code-map.md"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	for _, p := range kitdocs.CheckCodeMap(config()) {
		t.Error(p)
	}
}

func TestDocs(t *testing.T) {
	for _, p := range kitdocs.CheckDocs(config()) {
		t.Error(p)
	}
}
```

Задачи:

```yaml
tasks:
  docs:map:
    cmds:
      - go test ./internal/repodocs -run TestCodeMap -update
  check:docs:
    cmds:
      - go test -count=1 ./internal/repodocs
```

Новый пакет или страница без строки в `Areas` делают `check:docs` красным; после правки таблицы или комментария карту перегенерирует `docs:map`. Так устроена и карта самого kit: [internal/repodocs/areas.go](internal/repodocs/areas.go), [docs/code-map.md](docs/code-map.md).

## appimage-bootstrap

Загрузчик AppImage, который `AppRun` запускает до приложения: при запрете AppArmor на user namespaces (Ubuntu 23.10 и новее) он с согласия пользователя ставит профиль только для этого файла AppImage, иначе окно на WebKitGTK падает при старте. Сборка — только Linux, без CGO, с именем приложения:

```sh
CGO_ENABLED=0 GOOS=linux go build -trimpath -buildvcs=false \
  -ldflags "-s -w -X main.app=<слаг> -X main.title=<Название>" \
  -o <AppDir>/usr/libexec/appimage-bootstrap \
  github.com/yarkovaleksei/go-desktop-kit/cmd/appimage-bootstrap
```

Встраивание: исходный `AppRun` из AppDir переименовать в `AppRun.wails`, положить вместо него образец [cmd/appimage-bootstrap/AppRun](cmd/appimage-bootstrap/AppRun) и упаковать AppDir заново. Что делает загрузчик, коды возврата и договор с `AppRun` — в [cmd/appimage-bootstrap/README.md](cmd/appimage-bootstrap/README.md).

## Подключение

После выпуска `v0.1.0`:

```bash
go get github.com/yarkovaleksei/go-desktop-kit@latest
```

До выпуска модуль подключается локально через `go.work` в каталоге, где рядом лежат приложение и этот репозиторий. Файл `go.work` не коммитится.

```bash
go work init ./my-app ./go-desktop-kit
```

## Разработка

Правила репозитория и команды — в [AGENTS.md](AGENTS.md). Все проверки перед коммитом:

```bash
task check
```

Без отдельно установленного Task — `wails3 task check` или команды из таблицы в `AGENTS.md`.

## Лицензия

[MIT](LICENSE).
