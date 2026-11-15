package updater

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// appImageManager — Manager формата appimage с подставным перезапуском;
// AppImage лежит в отдельной папке «Приложения».
func appImageManager(t *testing.T, body []byte, appImage string, relaunch func(string) error) (*Manager, *fakeOpener) {
	t.Helper()
	g := newFakeGitHub(t, "v0.7.0", releaseFiles(FormatAppImage, "0.7.0", body))
	op := &fakeOpener{}
	m := New(Options{App: "demo", Repo: fakeRepo, Current: "0.6.0", Format: FormatAppImage, AppImage: appImage,
		Dir: filepath.Join(t.TempDir(), "updates"), Client: g.client(), Opener: op, Log: slog.New(slog.DiscardHandler)})
	m.relaunch = relaunch
	t.Cleanup(m.Close)
	ctx := context.Background()
	if st := m.Check(ctx); st.State != StateAvailable || st.Install != InstallReplace {
		t.Fatalf("Check: %+v", st)
	}
	if st := m.Download(ctx); st.State != StateReady || st.Command != "" {
		t.Fatalf("Download: %+v", st)
	}
	return m, op
}

// apps — папка с AppImage и файл старой версии в ней.
func apps(t *testing.T) (string, string) {
	t.Helper()
	folder := filepath.Join(t.TempDir(), "Приложения")
	if err := os.Mkdir(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	appImage := filepath.Join(folder, "Demo.AppImage")
	if err := os.WriteFile(appImage, []byte("старая версия"), 0o700); err != nil {
		t.Fatal(err)
	}
	return folder, appImage
}

func list(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func TestInstallAppImage(t *testing.T) {
	body := []byte("новая версия AppImage")
	folder, appImage := apps(t)
	var relaunched []string
	m, op := appImageManager(t, body, appImage, func(p string) error { relaunched = append(relaunched, p); return nil })

	how, err := m.Install(context.Background())
	if err != nil || how != InstallReplace {
		t.Fatalf("Install: %v %v", how, err)
	}
	if data, _ := os.ReadFile(appImage); string(data) != string(body) {
		t.Fatalf("AppImage не заменён: %q", data)
	}
	if info, _ := os.Stat(appImage); info.Mode().Perm() != 0o755 {
		t.Errorf("права %v", info.Mode())
	}
	if names := list(t, folder); !slices.Equal(names, []string{"Demo.AppImage"}) {
		t.Errorf("в папке лишнее: %v", names)
	}
	if !slices.Equal(relaunched, []string{appImage}) || len(op.list()) != 0 {
		t.Errorf("перезапуск %v, действия системы %v", relaunched, op.list())
	}
}

// Ярлык на AppImage остаётся ярлыком, заменяется файл, на который он указывает.
func TestInstallAppImageSymlink(t *testing.T) {
	body := []byte("новая версия")
	folder, appImage := apps(t)
	link := filepath.Join(folder, "demo")
	if err := os.Symlink(appImage, link); err != nil {
		t.Fatal(err)
	}
	var relaunched []string
	m, _ := appImageManager(t, body, link, func(p string) error { relaunched = append(relaunched, p); return nil })
	if _, err := m.Install(context.Background()); err != nil {
		t.Fatal(err)
	}
	if to, err := os.Readlink(link); err != nil || to != appImage {
		t.Errorf("ярлык: %q %v", to, err)
	}
	if data, _ := os.ReadFile(appImage); string(data) != string(body) {
		t.Errorf("файл не заменён: %q", data)
	}
	if !slices.Equal(relaunched, []string{appImage}) {
		t.Errorf("перезапуск: %v", relaunched)
	}
}

func TestInstallAppImageFailures(t *testing.T) {
	for _, tt := range []struct {
		name     string
		appImage func(t *testing.T) (folder, path string)
		relaunch error
		reason   string
		replaced bool
	}{
		{"путь AppImage не задан", func(t *testing.T) (string, string) { f, _ := apps(t); return f, "" }, nil, "no-appimage", false},
		{"AppImage нет на месте", func(t *testing.T) (string, string) {
			f, p := apps(t)
			return f, p + ".нет"
		}, nil, "replace", false},
		{"на месте AppImage каталог", func(t *testing.T) (string, string) {
			f, _ := apps(t)
			p := filepath.Join(f, "Каталог.AppImage")
			if err := os.Mkdir(p, 0o755); err != nil {
				t.Fatal(err)
			}
			return f, p
		}, nil, "replace", false},
		{"на месте AppImage канал", func(t *testing.T) (string, string) {
			f, _ := apps(t)
			p := filepath.Join(f, "Канал.AppImage")
			if err := syscall.Mkfifo(p, 0o600); err != nil {
				t.Fatal(err)
			}
			return f, p
		}, nil, "replace", false},
		{"папка только для чтения", func(t *testing.T) (string, string) {
			if os.Geteuid() == 0 {
				t.Skip("root пишет в папку без прав")
			}
			f, p := apps(t)
			if err := os.Chmod(f, 0o555); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(f, 0o755) })
			return f, p
		}, nil, "replace", false},
		{"помощник не запустился", func(t *testing.T) (string, string) { return apps(t) }, errors.New("нет bash"), "relaunch", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			folder, path := tt.appImage(t)
			before := list(t, folder)
			m, _ := appImageManager(t, []byte("новая версия"), path, func(string) error { return tt.relaunch })
			_, err := m.Install(context.Background())
			f := failure(err, "")
			if f.Code != "update.launch" || f.Params["reason"] != tt.reason {
				t.Fatalf("Install: %v", err)
			}
			if names := list(t, folder); !slices.Equal(names, before) {
				t.Errorf("в папке осталось лишнее: %v, было %v", names, before)
			}
			data, _ := os.ReadFile(filepath.Join(folder, "Demo.AppImage"))
			if replaced := string(data) == "новая версия"; replaced != tt.replaced {
				t.Errorf("заменён: %v, ждали %v", replaced, tt.replaced)
			}
			if st := m.Status(); st.State != StateReady {
				t.Errorf("после отказа пакет остаётся готовым: %+v", st)
			}
		})
	}
}

// TestRelaunchEnvironment: помощник получает окружение без следов прежнего
// монтирования и запускается через bash.
func TestRelaunchEnvironment(t *testing.T) {
	mount := "/tmp/.mount_DemoAbc123"
	cmd := relaunchCommand(42, "/home/u/Demo.AppImage", []string{
		"APPDIR=" + mount, "APPIMAGE=/home/u/Demo.AppImage", "ARGV0=./Demo.AppImage", "OWD=/home/u",
		"PATH=" + mount + ":" + mount + "/usr/sbin:/usr/bin:/bin", "LD_LIBRARY_PATH=" + mount + "/usr/lib",
		"GTK_PATH=" + mount + "/usr/lib/gtk-3.0", "HOME=/home/u",
	})
	if !slices.Equal(cmd.Env, []string{"PATH=/usr/bin:/bin", "HOME=/home/u"}) {
		t.Errorf("окружение: %q", cmd.Env)
	}
	if cmd.Path != "/bin/bash" || !slices.Equal(cmd.Args[len(cmd.Args)-2:], []string{"42", "/home/u/Demo.AppImage"}) {
		t.Errorf("команда: %q %q", cmd.Path, cmd.Args)
	}
}

// TestRelaunchArgs: помощник ждёт выхода процесса, закрывает унаследованные
// дескрипторы и запускает новый файл с аргументами.
func TestRelaunchArgs(t *testing.T) {
	work := t.TempDir()
	report := filepath.Join(work, "report")
	appImage := filepath.Join(work, "Новый Demo.AppImage")
	script := "#!/bin/sh\n[ -e /proc/$$/fd/3 ] && echo open \"$1\" > \"$REPORT\" || echo closed \"$1\" > \"$REPORT\"\n"
	if err := os.WriteFile(appImage, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	running := exec.Command("sleep", "0.5")
	if err := running.Start(); err != nil {
		t.Fatal(err)
	}
	inherited, err := os.Create(filepath.Join(work, "файл старого монтирования"))
	if err != nil {
		t.Fatal(err)
	}
	relaunch := exec.Command("/bin/bash", relaunchArgs(running.Process.Pid, appImage, "--smoke")...)
	relaunch.ExtraFiles = []*os.File{inherited}
	relaunch.Env = append(os.Environ(), "REPORT="+report)
	if err := relaunch.Start(); err != nil {
		t.Fatal(err)
	}
	inherited.Close()
	time.Sleep(200 * time.Millisecond)
	if _, err := os.Stat(report); err == nil {
		t.Fatal("новый файл запущен до выхода процесса")
	}
	_ = running.Wait()
	_ = relaunch.Wait()
	if data, _ := os.ReadFile(report); strings.TrimSpace(string(data)) != "closed --smoke" {
		t.Fatalf("отчёт %q", data)
	}
}
