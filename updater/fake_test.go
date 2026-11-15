package updater

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// fakeRepo — репозиторий подставного GitHub.
const fakeRepo = "owner/demo"

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// fakeAsset — вложение подставного выпуска. Пустые поля заполняются по
// умолчанию: адрес по тегу, размер и digest по содержимому, state uploaded.
type fakeAsset struct {
	Name   string `json:"name"`
	URL    string `json:"browser_download_url"`
	Size   int64  `json:"size"`
	Digest string `json:"digest,omitempty"`
	State  string `json:"state"`
	body   []byte
}

// fakeGitHub — подставной GitHub: API последнего выпуска и скачивание
// вложений. Транспорт клиента переписывает только адрес сервера, поэтому
// проверки хостов и перенаправлений идут по настоящим адресам GitHub.
type fakeGitHub struct {
	t        *testing.T
	server   *httptest.Server
	requests atomic.Int64
	inflight atomic.Int64 // идущие скачивания вложений
	peak     atomic.Int64 // наибольшее число одновременных скачиваний

	mu         sync.Mutex
	status     int    // ответ API; 0 — 200
	apiBody    []byte // готовое тело API вместо выпуска
	tag        string
	draft      bool
	prerelease bool
	assets     []fakeAsset
	headers    http.Header       // заголовки последнего запроса к API
	redirect   map[string]string // путь → адрес перенаправления
	hold       chan struct{}     // если задан, тело вложения обрывается после первого блока до закрытия
	cut        int               // если задан, вложение обрывается после cut байт при полном Content-Length
}

func newFakeGitHub(t *testing.T, tag string, files map[string][]byte) *fakeGitHub {
	t.Helper()
	g := &fakeGitHub{t: t, tag: tag, redirect: map[string]string{}}
	for name, body := range files {
		g.assets = append(g.assets, fakeAsset{Name: name, body: body})
	}
	g.server = httptest.NewTLSServer(http.HandlerFunc(g.serve))
	t.Cleanup(g.server.Close)
	return g
}

// sha — SHA-256 содержимого в hex.
func sha(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// downloadURL — адрес вложения по тегу.
func downloadURL(tag, name string) string {
	return "https://github.com/" + fakeRepo + "/releases/download/" + tag + "/" + name
}

func (g *fakeGitHub) release() []byte {
	if g.apiBody != nil {
		return g.apiBody
	}
	assets := make([]fakeAsset, len(g.assets))
	for i, a := range g.assets {
		if a.URL == "" {
			a.URL = downloadURL(g.tag, a.Name)
		}
		if a.Size == 0 {
			a.Size = int64(len(a.body))
		}
		if a.Digest == "" {
			a.Digest = "sha256:" + sha(a.body)
		}
		if a.State == "" {
			a.State = "uploaded"
		}
		assets[i] = a
	}
	b, err := json.Marshal(map[string]any{
		"tag_name": g.tag, "draft": g.draft, "prerelease": g.prerelease,
		"html_url": "https://example.com/не-та-страница", "assets": assets,
	})
	if err != nil {
		g.t.Fatal(err)
	}
	return b
}

func (g *fakeGitHub) serve(w http.ResponseWriter, r *http.Request) {
	g.requests.Add(1)
	g.mu.Lock()
	defer g.mu.Unlock()
	if to, ok := g.redirect[r.URL.Path]; ok {
		http.Redirect(w, r, to, http.StatusFound)
		return
	}
	if r.URL.Path == "/repos/"+fakeRepo+"/releases/latest" {
		g.headers = r.Header.Clone()
		if g.status != 0 {
			w.WriteHeader(g.status)
			return
		}
		_, _ = w.Write(g.release())
		return
	}
	name := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
	for _, a := range g.assets {
		if a.Name != name {
			continue
		}
		if n := g.inflight.Add(1); n > g.peak.Load() {
			g.peak.Store(n)
		}
		defer g.inflight.Add(-1)
		if g.hold != nil {
			hold := g.hold
			_, _ = w.Write(a.body[:1])
			w.(http.Flusher).Flush()
			g.mu.Unlock()
			select {
			case <-hold:
			case <-r.Context().Done():
			}
			g.mu.Lock()
			return
		}
		if g.cut > 0 {
			w.Header().Set("Content-Length", strconv.Itoa(len(a.body)))
			_, _ = w.Write(a.body[:min(g.cut, len(a.body))])
			return
		}
		_, _ = w.Write(a.body)
		return
	}
	http.NotFound(w, r)
}

// set меняет состояние подставного GitHub под замком.
func (g *fakeGitHub) set(f func(g *fakeGitHub)) {
	g.mu.Lock()
	defer g.mu.Unlock()
	f(g)
}

// client — клиент updater, который ходит на подставной сервер.
func (g *fakeGitHub) client() *Client {
	u, _ := url.Parse(g.server.URL)
	base := g.server.Client().Transport
	hc := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		clone := r.Clone(r.Context())
		addr := *r.URL
		addr.Scheme, addr.Host = u.Scheme, u.Host
		clone.URL = &addr
		return base.RoundTrip(clone)
	})}
	return &Client{Repo: fakeRepo, UserAgent: "demo-test", HTTP: hc}
}

// releaseFiles — пакет формата f версии v с содержимым body и файл сумм
// его системы.
func releaseFiles(f Format, v string, body []byte) map[string][]byte {
	n := Naming{App: "demo"}
	name, _ := n.Asset(v, f)
	return map[string][]byte{name: body, n.Sums(f): []byte(sha(body) + "  " + name + "\n")}
}
