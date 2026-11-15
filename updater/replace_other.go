//go:build !linux

package updater

import (
	"errors"

	"github.com/yarkovaleksei/go-desktop-kit/apperr"
)

// replaceAppImage: AppImage бывает только на Linux.
func (m *Manager) replaceAppImage(string) error {
	return apperr.New("update.launch", "reason", "unsupported")
}

// startRelaunch: перезапуск AppImage бывает только на Linux.
func startRelaunch(string) error {
	return errors.New("перезапуск AppImage есть только на Linux")
}
