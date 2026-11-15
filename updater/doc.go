// Package updater обновляет приложение через GitHub Releases: находит выпуск, скачивает пакет своего формата, сверяет его и подсказывает, как поставить.
//
// # Формат сборки
//
// Формат известен из сборки, а не угадывается по окружению: dmg, nsis, exe
// и AppImage получают метку при сборке (-X main.packageFormat=…), пакеты
// Linux кладут её в файл Naming.Marker. Формат определяет
// Naming.DetectFormat; без формата Manager находится в состоянии
// unsupported и в сеть не ходит.
//
// # Подключение
//
//	naming := updater.Naming{App: "demo"}
//	exe, _ := os.Executable()
//	appImage := os.Getenv("APPIMAGE")
//	m := updater.New(updater.Options{
//		App:      "demo",
//		Repo:     "owner/demo",
//		Current:  version, // версия сборки, X.Y.Z
//		Format:   naming.DetectFormat(packageFormat, runtime.GOOS, exe, appImage, os.ReadFile),
//		Dir:      filepath.Join(dataDir, "updates"), // каталог целиком принадлежит Manager
//		AppImage: appImage,
//		Opener:   systemOpener, // Reveal, Open, Run; в приложении на Wails — из wailsx
//		OnChange: func(st updater.Status) { /* отправить статус во фронтенд */ },
//	})
//	defer m.Close()
//
//	if st := m.Check(ctx); st.State == updater.StateAvailable {
//		m.Download(ctx) // блокирует до конца; прервать — m.Cancel()
//	}
//	how, err := m.Install(ctx)
//	if err == nil && (how == updater.InstallRun || how == updater.InstallReplace) {
//		quit() // установщику и новому AppImage нужно, чтобы приложение вышло
//	}
//
// Методы Manager синхронные: фон, сроки и события задаёт вызывающий
// (wailsx.UpdatesService). Одновременно идёт одна операция, повторный вызов
// возвращает текущий Status.
//
// # Что пакет не делает
//
// Пакеты deb, rpm и Arch он не ставит: показывает файл и готовую команду
// с sudo, команду выполняет пользователь. Подпись пакетов не проверяет:
// сумма SHA-256 берётся из файла сумм того же выпуска и сверяется с digest
// GitHub, то есть доверие — к владельцу репозитория. Токены GitHub не
// использует, пререлизы не предлагает. Текстов для пользователя в пакете
// нет: ошибки — *apperr.Error, в статусе — Failure с кодом update.*.
package updater
