package updater

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/yarkovaleksei/go-desktop-kit/apperr"
)

// code — код ошибки updater и её параметр reason.
func code(t *testing.T, err error) (string, string) {
	t.Helper()
	var ae *apperr.Error
	if !errors.As(err, &ae) {
		t.Fatalf("ошибка не *apperr.Error: %v", err)
	}
	return ae.Code, ae.Params["reason"]
}

func TestLatest(t *testing.T) {
	deb := []byte("пакет deb")
	g := newFakeGitHub(t, "v1.2.0", map[string][]byte{"demo_1.2.0_amd64.deb": deb})
	g.set(func(g *fakeGitHub) {
		g.assets = append(g.assets,
			fakeAsset{Name: "SHA256SUMS-linux.txt", Digest: "sha256:" + strings.ToUpper(sha([]byte("суммы"))), body: []byte("суммы")},
			fakeAsset{Name: "без-digest.txt", Digest: "md5:abc", body: []byte("x")},
			fakeAsset{Name: "недогружен.deb", State: "starter", body: []byte("x")},
			fakeAsset{Name: "state-неизвестен.deb", State: "-", body: []byte("x")},
		)
	})
	r, err := g.client().Latest(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if r.Tag != "v1.2.0" || r.Version != "1.2.0" || r.NotesURL != "https://github.com/"+fakeRepo+"/releases/tag/v1.2.0" {
		t.Errorf("выпуск: %+v", r)
	}
	if a, ok := r.asset("demo_1.2.0_amd64.deb"); !ok || a.URL != downloadURL("v1.2.0", a.Name) || a.Size != int64(len(deb)) || a.Digest != sha(deb) {
		t.Errorf("пакет: %+v %v", a, ok)
	}
	if a, _ := r.asset("SHA256SUMS-linux.txt"); a.Digest != sha([]byte("суммы")) {
		t.Errorf("digest не приведён к строчным: %q", a.Digest)
	}
	if a, ok := r.asset("без-digest.txt"); !ok || a.Digest != "" {
		t.Errorf("digest не SHA-256 должен стать пустым: %+v", a)
	}
	for _, name := range []string{"недогружен.deb", "state-неизвестен.deb"} {
		if _, ok := r.asset(name); ok {
			t.Errorf("%s: вложение не в state uploaded осталось", name)
		}
	}
	h := g.headers
	if h.Get("User-Agent") != "demo-test" || h.Get("Accept") != "application/vnd.github+json" || h.Get("X-GitHub-Api-Version") == "" {
		t.Errorf("заголовки: %v", h)
	}
}

func TestLatestRejects(t *testing.T) {
	asset := func(f func(a *fakeAsset)) func(g *fakeGitHub) {
		return func(g *fakeGitHub) { f(&g.assets[0]) }
	}
	for _, tt := range []struct {
		name   string
		change func(g *fakeGitHub)
		code   string
		reason string
	}{
		{"404", func(g *fakeGitHub) { g.status = http.StatusNotFound }, "update.no-release", "not-found"},
		{"403", func(g *fakeGitHub) { g.status = http.StatusForbidden }, "update.rate-limited", ""},
		{"429", func(g *fakeGitHub) { g.status = http.StatusTooManyRequests }, "update.rate-limited", ""},
		{"502", func(g *fakeGitHub) { g.status = http.StatusBadGateway }, "update.http", ""},
		{"не JSON", func(g *fakeGitHub) { g.apiBody = []byte("<html>") }, "update.bad-release", "json"},
		{"тело больше 1 МиБ", func(g *fakeGitHub) { g.apiBody = bytes.Repeat([]byte(" "), maxAPIBody+1) }, "update.bad-release", "too-large"},
		{"черновик", func(g *fakeGitHub) { g.draft = true }, "update.no-release", "draft"},
		{"пререлиз", func(g *fakeGitHub) { g.prerelease = true }, "update.no-release", "prerelease"},
		{"тег с хвостом", func(g *fakeGitHub) { g.tag = "v1.2.0-rc1" }, "update.no-release", "tag"},
		{"тег без v", func(g *fakeGitHub) { g.tag = "1.2.0" }, "update.no-release", "tag"},
		{"тег с ведущим нулём", func(g *fakeGitHub) { g.tag = "v1.02.0" }, "update.no-release", "tag"},
		{"чужой хост в адресе", asset(func(a *fakeAsset) { a.URL = "https://example.com/demo_1.2.0_amd64.deb" }), "update.host", ""},
		{"http в адресе", asset(func(a *fakeAsset) { a.URL = "http://github.com/" + fakeRepo + "/releases/download/v1.2.0/" + a.Name }), "update.host", ""},
		{"пользователь в адресе", asset(func(a *fakeAsset) {
			a.URL = "https://user:pass@github.com/" + fakeRepo + "/releases/download/v1.2.0/" + a.Name
		}), "update.host", ""},
		{"порт в адресе", asset(func(a *fakeAsset) {
			a.URL = "https://github.com:8443/" + fakeRepo + "/releases/download/v1.2.0/" + a.Name
		}), "update.host", ""},
		{"адрес другого тега", asset(func(a *fakeAsset) { a.URL = downloadURL("v1.3.0", a.Name) }), "update.bad-release", "asset-url"},
		{"адрес другого репозитория", asset(func(a *fakeAsset) { a.URL = "https://github.com/other/demo/releases/download/v1.2.0/" + a.Name }), "update.bad-release", "asset-url"},
		{"адрес другого файла", asset(func(a *fakeAsset) { a.URL = downloadURL("v1.2.0", "other.deb") }), "update.bad-release", "asset-url"},
		{"размер не больше нуля", asset(func(a *fakeAsset) { a.Size = -1 }), "update.bad-release", "asset-size"},
		{"размер больше 2 ГиБ", asset(func(a *fakeAsset) { a.Size = maxPackage + 1 }), "update.size", "too-large"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			g := newFakeGitHub(t, "v1.2.0", map[string][]byte{"demo_1.2.0_amd64.deb": []byte("пакет")})
			g.set(tt.change)
			_, err := g.client().Latest(context.Background())
			if c, r := code(t, err); c != tt.code || r != tt.reason {
				t.Errorf("код %s (%s), ждали %s (%s): %v", c, r, tt.code, tt.reason, err)
			}
		})
	}
}

func TestLatestNetwork(t *testing.T) {
	t.Run("отмена", func(t *testing.T) {
		g := newFakeGitHub(t, "v1.2.0", nil)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err := g.client().Latest(ctx)
		if c, _ := code(t, err); c != "update.canceled" || !errors.Is(err, context.Canceled) {
			t.Errorf("отмена: %v", err)
		}
	})
	t.Run("срок вышел", func(t *testing.T) {
		g := newFakeGitHub(t, "v1.2.0", nil)
		ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		defer cancel()
		_, err := g.client().Latest(ctx)
		if c, r := code(t, err); c != "update.network" || r != "timeout" {
			t.Errorf("срок: %v", err)
		}
	})
	t.Run("сервер недоступен", func(t *testing.T) {
		g := newFakeGitHub(t, "v1.2.0", nil)
		c := g.client()
		g.server.Close()
		_, err := c.Latest(context.Background())
		if c, _ := code(t, err); c != "update.network" || strings.Contains(err.Error(), "api.github.com") {
			t.Errorf("сеть: %v", err)
		}
	})
	t.Run("API не в списке хостов", func(t *testing.T) {
		g := newFakeGitHub(t, "v1.2.0", nil)
		c := g.client()
		c.Hosts = []string{"github.com"}
		_, err := c.Latest(context.Background())
		if c, _ := code(t, err); c != "update.host" || g.requests.Load() != 0 {
			t.Errorf("хост: %v, запросов %d", err, g.requests.Load())
		}
	})
}

// failWriter отказывает в записи, как переполненный диск.
type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, errors.New("нет места") }

func TestFetch(t *testing.T) {
	const name = "demo_1.2.0_amd64.deb"
	body := bytes.Repeat([]byte("пакет"), 50_000) // несколько блоков чтения
	path := "/" + fakeRepo + "/releases/download/v1.2.0/" + name
	cdn := "https://release-assets.githubusercontent.com/cdn/" + name
	for _, tt := range []struct {
		name   string
		change func(g *fakeGitHub)
		limit  int64
		w      io.Writer
		code   string
		reason string
	}{
		{"перенаправление на хранилище", func(g *fakeGitHub) { g.redirect[path] = cdn }, 0, nil, "", ""},
		{"пять перенаправлений", func(g *fakeGitHub) {
			for i, next := range []string{"/r1", "/r2", "/r3", "/r4", "/cdn/" + name} {
				from := []string{path, "/r1", "/r2", "/r3", "/r4"}[i]
				g.redirect[from] = "https://github.com" + next
			}
		}, 0, nil, "", ""},
		{"шесть перенаправлений", func(g *fakeGitHub) {
			for i, next := range []string{"/r1", "/r2", "/r3", "/r4", "/r5", "/cdn/" + name} {
				from := []string{path, "/r1", "/r2", "/r3", "/r4", "/r5"}[i]
				g.redirect[from] = "https://github.com" + next
			}
		}, 0, nil, "update.network", "redirects"},
		{"перенаправление на чужой хост", func(g *fakeGitHub) { g.redirect[path] = "https://example.org/x?secret=hidden" }, 0, nil, "update.host", ""},
		{"перенаправление на http", func(g *fakeGitHub) { g.redirect[path] = "http://release-assets.githubusercontent.com/cdn/" + name }, 0, nil, "update.host", ""},
		{"404", func(g *fakeGitHub) { g.assets = nil }, 0, nil, "update.http", ""},
		{"тело больше лимита", nil, int64(len(body)) - 1, nil, "update.size", "too-large"},
		{"запись не удалась", nil, 0, failWriter{}, "update.write", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			g := newFakeGitHub(t, "v1.2.0", map[string][]byte{name: body})
			if tt.change != nil {
				g.set(tt.change)
			}
			limit := tt.limit
			if limit == 0 {
				limit = maxPackage
			}
			var buf bytes.Buffer
			w := tt.w
			if w == nil {
				w = &buf
			}
			n, err := g.client().fetch(context.Background(), downloadURL("v1.2.0", name), w, limit, nil)
			if tt.code == "" {
				if err != nil || n != int64(len(body)) || !bytes.Equal(buf.Bytes(), body) {
					t.Fatalf("скачано %d из %d: %v", n, len(body), err)
				}
				return
			}
			if c, r := code(t, err); c != tt.code || r != tt.reason {
				t.Errorf("код %s (%s), ждали %s (%s): %v", c, r, tt.code, tt.reason, err)
			}
			if strings.Contains(err.Error(), "secret") {
				t.Errorf("ошибка раскрыла адрес перенаправления: %v", err)
			}
			if int64(buf.Len()) > limit || n != int64(buf.Len()) {
				t.Errorf("записано %d при лимите %d, насчитано %d", buf.Len(), limit, n)
			}
		})
	}
}

func TestFetchProgress(t *testing.T) {
	const name = "demo-1.2.0-x86_64.AppImage"
	body := bytes.Repeat([]byte("x"), 1<<20) // не меньше 16 блоков чтения
	for _, tt := range []struct {
		name string
		step time.Duration // на сколько сдвигаются часы при каждом взгляде на них
		many bool          // промежуточные отметки есть
	}{
		{"часы стоят — только итог", 0, false},
		{"шаг 50 мс — отметки не чаще 200 мс", 50 * time.Millisecond, true},
		{"шаг 1 с — отметка на каждый блок", time.Second, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			g := newFakeGitHub(t, "v1.2.0", map[string][]byte{name: body})
			c := g.client()
			start := time.Unix(0, 0)
			now := start
			c.now = func() time.Time { now = now.Add(tt.step); return now }
			var marks []int64
			var at []time.Time
			n, err := c.fetch(context.Background(), downloadURL("v1.2.0", name), io.Discard, maxPackage, func(n int64) {
				marks, at = append(marks, n), append(at, now)
			})
			if err != nil || n != int64(len(body)) {
				t.Fatalf("скачано %d: %v", n, err)
			}
			if len(marks) == 0 || marks[len(marks)-1] != n {
				t.Fatalf("нет итоговой отметки: %v", marks)
			}
			if many := len(marks) > 1; many != tt.many {
				t.Errorf("отметок %d: %v", len(marks), marks)
			}
			prev := start
			for i := range len(marks) - 1 { // итоговая отметка ставится всегда
				if at[i].Sub(prev) < progressStep {
					t.Errorf("отметка %d через %v после предыдущей", i, at[i].Sub(prev))
				}
				if i > 0 && marks[i] < marks[i-1] {
					t.Errorf("прогресс убывает: %v", marks)
				}
				prev = at[i]
			}
		})
	}
}

func TestFetchCancel(t *testing.T) {
	const name = "demo_1.2.0_amd64.deb"
	g := newFakeGitHub(t, "v1.2.0", map[string][]byte{name: []byte("пакет целиком")})
	hold := make(chan struct{})
	defer close(hold)
	g.set(func(g *fakeGitHub) { g.hold = hold })
	c := g.client()
	now := time.Unix(0, 0)
	c.now = func() time.Time { now = now.Add(time.Second); return now }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// Первый блок пришёл, сервер держит остальное: отмена должна оборвать чтение.
	n, err := c.fetch(ctx, downloadURL("v1.2.0", name), io.Discard, maxPackage, func(int64) { cancel() })
	if c, _ := code(t, err); c != "update.canceled" || n != 1 {
		t.Errorf("отмена после %d байт: %v", n, err)
	}
}

// Отмена, пришедшая вместе с концом ответа, — всё равно отмена: иначе
// оборванное пользователем скачивание выглядело бы успешным.
func TestFetchCancelAtEnd(t *testing.T) {
	const name = "demo_1.2.0_amd64.deb"
	g := newFakeGitHub(t, "v1.2.0", map[string][]byte{name: []byte("пакет целиком")})
	c := g.client()
	now := time.Unix(0, 0)
	c.now = func() time.Time { now = now.Add(time.Second); return now }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_, err := c.fetch(ctx, downloadURL("v1.2.0", name), io.Discard, maxPackage, func(int64) { cancel() })
	if c, _ := code(t, err); c != "update.canceled" {
		t.Errorf("отмена в конце ответа: %v", err)
	}
}

// Адреса, которые fetch отвергает до запроса.
func TestFetchRejectsAddress(t *testing.T) {
	g := newFakeGitHub(t, "v1.2.0", nil)
	for _, addr := range []string{
		"http://github.com/file",
		"https://user:pass@github.com/file",
		"https://github.com:444/file",
		"https://github.com/file#frag",
		"https://example.org/file",
		"://не-адрес",
	} {
		_, err := g.client().fetch(context.Background(), addr, io.Discard, maxPackage, nil)
		if c, _ := code(t, err); c != "update.host" {
			t.Errorf("%s: %v", addr, err)
		}
	}
	if n := g.requests.Load(); n != 0 {
		t.Errorf("запросов %d", n)
	}
}
