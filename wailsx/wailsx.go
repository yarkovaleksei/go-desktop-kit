// Package wailsx связывает пакеты kit с Wails v3: сервис обновлений, события, действия системы и рабочий стол.
//
// Это единственный пакет kit, который импортирует Wails; остальные пакеты
// работают и без него. Сервисы регистрируются в приложении как обычные
// сервисы Wails, их привязки и типы событий Wails генерирует в
// frontend/bindings проекта-потребителя.
package wailsx

import (
	"context"
	"errors"
	"os"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/yarkovaleksei/go-desktop-kit/internal/appimageenv"
	"github.com/yarkovaleksei/go-desktop-kit/opener"
	"github.com/yarkovaleksei/go-desktop-kit/procrun"
	"github.com/yarkovaleksei/go-desktop-kit/updater"
)

// Emit отправляет событие name с данными data во все окна. Без запущенного
// приложения (в тестах, до application.New) ничего не делает.
func Emit(name string, data any) {
	if a := application.Get(); a != nil {
		a.Event.Emit(name, data)
	}
}

// Opener — действия системы с готовым пакетом обновления: показать в папке,
// открыть, запустить установщик.
func Opener() updater.Opener { return systemOpener{} }

type systemOpener struct{}

// Reveal показывает файл в файловом менеджере и выделяет его. Wails умеет
// выделять файл и на Linux; если не вышло, папку открывает opener.
func (systemOpener) Reveal(ctx context.Context, path string) error {
	if a := application.Get(); a != nil {
		if err := a.Env.OpenFileManager(path, true); err == nil {
			return nil
		}
	}
	return opener.Reveal(ctx, path)
}

// Open открывает файл программой системы по умолчанию.
func (systemOpener) Open(ctx context.Context, path string) error {
	return opener.Open(ctx, path)
}

// Run запускает установщик вне привязки к жизни приложения: установщик
// должен пережить и вызов, и выход приложения. Ожидание не нужно — после
// запуска приложение закрывается, чтобы установщик мог заменить его файлы.
func (systemOpener) Run(ctx context.Context, path string) error {
	if path == "" {
		return errors.New("не задан путь установщика")
	}
	_, _, err := procrun.Spawn(ctx, procrun.Command{Path: path, Env: appimageenv.Clean(os.Environ())}, 0)
	return err
}
