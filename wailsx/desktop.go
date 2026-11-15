package wailsx

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"sync/atomic"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"
)

// SingleInstance — параметры одного экземпляра для application.Options.
// Идентификатор — productID плюс хэш каталога настроек: приложение с другим
// каталогом (режим разработки, тесты) не мешает установленному. onSecond
// вызывается, когда повторный запуск должен показать окно, то есть без
// HiddenFlag; его аргументы — аргументы повторного запуска.
func SingleInstance(productID, configDir string, onSecond func(args []string)) *application.SingleInstanceOptions {
	return &application.SingleInstanceOptions{
		UniqueID: instanceID(productID, configDir),
		OnSecondInstanceLaunch: func(d application.SecondInstanceData) {
			if onSecond != nil && showOnSecondLaunch(d.Args) {
				onSecond(d.Args)
			}
		},
	}
}

// instanceID стабилен для одного каталога и различается для разных.
func instanceID(productID, configDir string) string {
	sum := sha256.Sum256([]byte(filepath.Clean(configDir)))
	return productID + ".c" + hex.EncodeToString(sum[:6])
}

// showOnSecondLaunch: повторный запуск с HiddenFlag (автозапуск поверх уже
// работающего приложения) окно не показывает.
func showOnSecondLaunch(args []string) bool {
	return !slices.Contains(args, HiddenFlag)
}

// Notifier показывает уведомления ОС через сервис уведомлений Wails. Сервис
// ns нужно зарегистрировать в application.Options.Services.
type Notifier struct {
	ns     *notifications.NotificationService
	prefix string
	seq    atomic.Uint64
}

// NewNotifier готовит уведомления с идентификаторами «<idPrefix>-<номер>».
// onClick получает data уведомления, на которое нажал пользователь.
func NewNotifier(ns *notifications.NotificationService, idPrefix string, onClick func(data map[string]any)) *Notifier {
	ns.OnNotificationResponse(func(r notifications.NotificationResult) {
		if r.Error != nil {
			slog.Warn("ответ на уведомление", "error", r.Error)
			return
		}
		if onClick != nil {
			onClick(r.Response.UserInfo)
		}
	})
	return &Notifier{ns: ns, prefix: idPrefix}
}

// Send показывает уведомление. data вернётся в onClick при нажатии.
func (n *Notifier) Send(title, body string, data map[string]any) error {
	return n.ns.SendNotification(notifications.NotificationOptions{
		ID:    n.nextID(),
		Title: title,
		Body:  body,
		Data:  data,
	})
}

func (n *Notifier) nextID() string {
	return fmt.Sprintf("%s-%d", n.prefix, n.seq.Add(1))
}
