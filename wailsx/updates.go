package wailsx

import (
	"context"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/yarkovaleksei/go-desktop-kit/apperr"
	"github.com/yarkovaleksei/go-desktop-kit/updater"
)

// EventUpdateStatus — смена состояния обновления; данные — updater.Status.
// Скачивание идёт в фоне, и прогресс приходит этим событием.
const EventUpdateStatus = "update:status"

func init() {
	// Регистрация даёт типизированное событие в привязках (frontend/bindings).
	application.RegisterEvent[updater.Status](EventUpdateStatus)
}

// Сроки операций.
const (
	checkTimeout    = 20 * time.Second
	downloadTimeout = 30 * time.Minute
	// quitDelay — пауза перед выходом после запуска установщика: ответ
	// Install должен успеть дойти до фронтенда.
	quitDelay = 300 * time.Millisecond
)

// UpdatesService — сервис Wails для обновления из приложения: проверка,
// скачивание в фоне, отмена и установка. Каждая смена статуса уходит
// событием EventUpdateStatus; у снимков растёт Revision, и фронтенд
// отбрасывает устаревшие, в каком бы порядке пришли ответ вызова и события.
type UpdatesService struct {
	m *updater.Manager
	// quit закрывает приложение; подменяется в тестах.
	quit func()
}

// NewUpdatesService готовит сервис над updater.Manager. Пустой o.Opener
// заменяется на Opener(). o.OnChange, если задан, вызывается при каждой
// смене статуса перед отправкой события.
func NewUpdatesService(o updater.Options) *UpdatesService {
	return &UpdatesService{m: updater.New(withDefaults(o)), quit: quitApp}
}

// withDefaults подставляет Opener и отправку события в параметры Manager.
func withDefaults(o updater.Options) updater.Options {
	if o.Opener == nil {
		o.Opener = Opener()
	}
	onChange := o.OnChange
	o.OnChange = func(st updater.Status) {
		if onChange != nil {
			onChange(st)
		}
		Emit(EventUpdateStatus, st)
	}
	return o
}

// Status — текущее состояние, без сети.
func (s *UpdatesService) Status() updater.Status { return s.m.Status() }

// Check спрашивает GitHub о последнем выпуске. Ошибка — в поле error статуса.
func (s *UpdatesService) Check(ctx context.Context) updater.Status {
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	return s.m.Check(ctx)
}

// Download начинает скачивание в фоне и сразу возвращает текущий статус.
// Прогресс и итог приходят событием EventUpdateStatus; прервать — Cancel.
// Срок вызова на скачивание не действует: оно живёт до ServiceShutdown.
func (s *UpdatesService) Download() updater.Status {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), downloadTimeout)
		defer cancel()
		s.m.Download(ctx) // после ServiceShutdown сразу возвращается
	}()
	return s.m.Status()
}

// Cancel прерывает идущую операцию.
func (s *UpdatesService) Cancel() { s.m.Cancel() }

// Install ставит скачанный пакет. Если установщику или новому AppImage
// нужно, чтобы приложение вышло (updater.InstallRun, updater.InstallReplace),
// приложение закрывается через короткую паузу.
func (s *UpdatesService) Install(ctx context.Context) error {
	how, err := s.m.Install(ctx)
	if err != nil {
		// Manager отдаёт *apperr.Error; чужая ошибка получает код update.unknown.
		return apperr.From(err, "update.unknown")
	}
	if quitAfter(how) {
		time.AfterFunc(quitDelay, s.quit)
	}
	return nil
}

// quitAfter сообщает, что после установки способом how приложение должно
// выйти: установщик заменяет его файлы, новый AppImage запускается после выхода.
func quitAfter(how updater.Install) bool {
	return how == updater.InstallRun || how == updater.InstallReplace
}

// ServiceShutdown прерывает операцию при выходе приложения и ждёт её
// завершения. После него операции не начинаются.
func (s *UpdatesService) ServiceShutdown() error {
	s.m.Close()
	return nil
}

func quitApp() {
	if a := application.Get(); a != nil {
		a.Quit()
	}
}
