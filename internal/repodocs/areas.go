// Package repodocs хранит таблицу областей карты кода самого go-desktop-kit; тесты пакета сверяют карту и документы репозитория.
//
// Новый пакет без строки в Areas роняет TestCodeMap: так карта не отстаёт
// от кода. После правки таблицы или комментария пакета карту
// перегенерирует `task docs:map`.
package repodocs

import kitdocs "github.com/yarkovaleksei/go-desktop-kit/repodocs"

// Areas — области kit в порядке карты. Документы-владельцы библиотечных
// областей — таблица пакетов README и CHANGELOG: изменение поведения
// пакета описывается в них в том же коммите.
var Areas = []kitdocs.Area{
	{
		Title:    "Каталоги, файлы и настройки",
		Docs:     []string{"README.md#пакеты", "CHANGELOG.md"},
		Packages: []string{"appdirs", "atomicfile", "settings", "windowstate"},
	},
	{
		Title:    "Контракт с фронтендом",
		Docs:     []string{"README.md#пакеты", "CHANGELOG.md"},
		Packages: []string{"apperr", "wire", "smoke"},
	},
	{
		Title:    "Система и внешние программы",
		Docs:     []string{"README.md#пакеты", "CHANGELOG.md"},
		Packages: []string{"applog", "procrun", "opener", "autostart", "internal/appimageenv"},
	},
	{
		Title:    "Обновления",
		Docs:     []string{"README.md#updater", "README.md#пакеты", "CHANGELOG.md"},
		Packages: []string{"updater"},
	},
	{
		Title:    "Связка с Wails",
		Docs:     []string{"README.md#пакеты", "CHANGELOG.md"},
		Packages: []string{"wailsx"},
	},
	{
		Title:    "Выпуск",
		Docs:     []string{"README.md#пакеты", "CHANGELOG.md"},
		Packages: []string{"release", "cmd/relkit", "internal/fakegh"},
	},
	{
		Title:    "Загрузчик AppImage",
		Docs:     []string{"cmd/appimage-bootstrap/README.md", "README.md#пакеты", "CHANGELOG.md"},
		Packages: []string{"cmd/appimage-bootstrap"},
		Paths:    []string{"cmd/appimage-bootstrap/AppRun"},
	},
	{
		Title:    "Проверки репозитория",
		Docs:     []string{"AGENTS.md#правила-репозитория", "AGENTS.md#команды"},
		Packages: []string{"repodocs", "internal/repodocs", "internal/archtest"},
		Paths:    []string{"Taskfile.yml", ".github/workflows", "go.mod"},
	},
}
