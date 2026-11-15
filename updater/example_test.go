package updater_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"

	"github.com/yarkovaleksei/go-desktop-kit/updater"
)

// Пример из комментария пакета: проверка, скачивание и установка. Без
// вывода, поэтому тест его только компилирует и в сеть не ходит.
func ExampleNew() {
	var (
		ctx           = context.Background()
		version       = "0.6.0"
		packageFormat = "" // в сборке задаётся -X main.packageFormat=…
		dataDir       = os.TempDir()
		systemOpener  updater.Opener
		quit          = func() {}
	)
	naming := updater.Naming{App: "demo"}
	exe, _ := os.Executable()
	appImage := os.Getenv("APPIMAGE")
	m := updater.New(updater.Options{
		App:      "demo",
		Repo:     "owner/demo",
		Current:  version,
		Format:   naming.DetectFormat(packageFormat, runtime.GOOS, exe, appImage, os.ReadFile),
		Dir:      filepath.Join(dataDir, "updates"),
		AppImage: appImage,
		Opener:   systemOpener,
		OnChange: func(st updater.Status) {},
	})
	defer m.Close()

	if st := m.Check(ctx); st.State == updater.StateAvailable {
		m.Download(ctx)
	}
	how, err := m.Install(ctx)
	if err == nil && (how == updater.InstallRun || how == updater.InstallReplace) {
		quit()
	}
}
