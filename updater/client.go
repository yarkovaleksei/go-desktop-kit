package updater

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/yarkovaleksei/go-desktop-kit/apperr"
)

// DefaultHosts — куда клиенту разрешено ходить: API, страница выпуска и
// хранилища вложений, на которые github.com перенаправляет скачивание.
var DefaultHosts = []string{"api.github.com", "github.com", "objects.githubusercontent.com", "release-assets.githubusercontent.com"}

const (
	maxAPIBody   = 1 << 20  // ответ API о выпуске
	maxSumsBody  = 64 << 10 // файл сумм
	maxPackage   = 2 << 30  // пакет
	maxRedirects = 5
	progressStep = 200 * time.Millisecond
)

// stableTag — тег, который приложение готово предложить: vX.Y.Z без
// ведущих нулей и хвостов.
var stableTag = regexp.MustCompile(`^v(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)$`)

// Release — опубликованный выпуск на GitHub.
type Release struct {
	Tag      string  // vX.Y.Z
	Version  string  // тег без «v»
	NotesURL string  // страница выпуска; строится по Repo и тегу, а не берётся из ответа
	Assets   []Asset // только полностью загруженные вложения
}

// Asset — вложение выпуска.
type Asset struct {
	Name   string
	URL    string // https://github.com/<Repo>/releases/download/<тег>/<имя>
	Size   int64
	Digest string // SHA-256 строчными hex из поля digest API; пусто, если GitHub его не дал
}

// asset — вложение с именем name.
func (r Release) asset(name string) (Asset, bool) {
	for _, a := range r.Assets {
		if a.Name == name {
			return a, true
		}
	}
	return Asset{}, false
}

// Client ходит к GitHub без токенов. Repo — «владелец/репозиторий». Hosts
// пуст — DefaultHosts. HTTP пуст — клиент без общего срока: сроки задаёт
// контекст вызова. CheckRedirect у HTTP заменяется своим.
type Client struct {
	Repo      string
	UserAgent string
	Hosts     []string
	HTTP      *http.Client

	now func() time.Time // часы прогресса; nil — time.Now
}

func (c *Client) hosts() []string {
	if len(c.Hosts) == 0 {
		return DefaultHosts
	}
	return c.Hosts
}

func (c *Client) clock() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

// allowed проверяет адрес: только https, разрешённый хост, без
// пользователя, порта и фрагмента.
func (c *Client) allowed(u *url.URL) error {
	if u.Scheme != "https" || u.User != nil || u.Port() != "" || u.Fragment != "" || !slices.Contains(c.hosts(), u.Host) {
		return apperr.New("update.host", "host", u.Hostname())
	}
	return nil
}

// client — копия HTTP, которая не уходит с разрешённых хостов и не делает
// больше maxRedirects перенаправлений.
func (c *Client) client() *http.Client {
	hc := http.Client{}
	if c.HTTP != nil {
		hc = *c.HTTP
	}
	hc.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) > maxRedirects {
			return apperr.New("update.network", "reason", "redirects")
		}
		return c.allowed(req.URL)
	}
	return &hc
}

// get выполняет GET и возвращает ответ с любым статусом.
func (c *Client) get(ctx context.Context, raw, accept string) (*http.Response, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, apperr.New("update.host", "host", "")
	}
	if err := c.allowed(u); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, apperr.Wrap(err, "update.network")
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if c.UserAgent != "" {
		req.Header.Set("User-Agent", c.UserAgent)
	}
	resp, err := c.client().Do(req)
	if err != nil {
		return nil, netErr(ctx, err)
	}
	return resp, nil
}

// netErr приводит ошибку запроса или чтения к коду. Адрес из url.Error
// отбрасывается: подписанный адрес хранилища вложений — почти секрет, ему
// не место ни в журнале, ни в интерфейсе.
func netErr(ctx context.Context, err error) error {
	var ae *apperr.Error
	switch {
	case errors.As(err, &ae):
		return ae
	case errors.Is(ctx.Err(), context.Canceled):
		return apperr.Wrap(context.Canceled, "update.canceled")
	case ctx.Err() != nil:
		return apperr.Wrap(ctx.Err(), "update.network", "reason", "timeout")
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	return apperr.Wrap(err, "update.network")
}

// apiRelease — нужные поля ответа API.
type apiRelease struct {
	TagName    string `json:"tag_name"`
	Draft      bool   `json:"draft"`
	Prerelease bool   `json:"prerelease"`
	Assets     []struct {
		Name   string `json:"name"`
		URL    string `json:"browser_download_url"`
		Size   int64  `json:"size"`
		Digest string `json:"digest"`
		State  string `json:"state"`
	} `json:"assets"`
}

// Latest — последний опубликованный выпуск Repo.
//
// Нет выпуска (404), черновик, пререлиз и тег не vX.Y.Z — update.no-release
// с причиной в параметре reason, а не «версия актуальна»: опечатка в Repo
// не должна молча выдавать «обновлений нет». Вложения с state не uploaded
// отбрасываются. Адрес вложения на чужом хосте — update.host, адрес не по
// тегу или размер не больше нуля — update.bad-release, размер больше 2 ГиБ —
// update.size.
func (c *Client) Latest(ctx context.Context) (Release, error) {
	resp, err := c.get(ctx, "https://api.github.com/repos/"+c.Repo+"/releases/latest", "application/vnd.github+json")
	if err != nil {
		return Release{}, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return Release{}, apperr.New("update.no-release", "reason", "not-found")
	case http.StatusForbidden, http.StatusTooManyRequests:
		return Release{}, apperr.New("update.rate-limited", "status", fmt.Sprint(resp.StatusCode))
	default:
		return Release{}, apperr.New("update.http", "status", fmt.Sprint(resp.StatusCode))
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxAPIBody+1))
	if err != nil {
		return Release{}, netErr(ctx, err)
	}
	if len(body) > maxAPIBody {
		return Release{}, apperr.New("update.bad-release", "reason", "too-large")
	}
	var raw apiRelease
	if err := json.Unmarshal(body, &raw); err != nil {
		return Release{}, apperr.Wrap(err, "update.bad-release", "reason", "json")
	}
	switch {
	case raw.Draft:
		return Release{}, apperr.New("update.no-release", "reason", "draft")
	case raw.Prerelease:
		return Release{}, apperr.New("update.no-release", "reason", "prerelease")
	case !stableTag.MatchString(raw.TagName):
		return Release{}, apperr.New("update.no-release", "reason", "tag")
	}
	page := "https://github.com/" + c.Repo + "/releases/"
	r := Release{Tag: raw.TagName, Version: strings.TrimPrefix(raw.TagName, "v"), NotesURL: page + "tag/" + raw.TagName}
	for _, a := range raw.Assets {
		if a.State != "uploaded" {
			continue // вложение ещё загружается или загрузка оборвалась
		}
		u, err := url.Parse(a.URL)
		if err != nil {
			return Release{}, apperr.New("update.bad-release", "reason", "asset-url", "asset", a.Name)
		}
		if err := c.allowed(u); err != nil {
			return Release{}, err
		}
		switch {
		case a.URL != page+"download/"+raw.TagName+"/"+a.Name:
			return Release{}, apperr.New("update.bad-release", "reason", "asset-url", "asset", a.Name)
		case a.Size <= 0:
			return Release{}, apperr.New("update.bad-release", "reason", "asset-size", "asset", a.Name)
		case a.Size > maxPackage:
			return Release{}, apperr.New("update.size", "reason", "too-large", "asset", a.Name)
		}
		digest := ""
		if hex, ok := strings.CutPrefix(a.Digest, "sha256:"); ok && isHexSHA256(hex) {
			digest = strings.ToLower(hex)
		}
		r.Assets = append(r.Assets, Asset{Name: a.Name, URL: a.URL, Size: a.Size, Digest: digest})
	}
	return r, nil
}

// fetch пишет тело ответа по адресу raw в w, не больше limit байт: лишний
// блок не записывается совсем. progress получает число принятых байт не
// чаще раза в 200 мс и обязательно в конце.
func (c *Client) fetch(ctx context.Context, raw string, w io.Writer, limit int64, progress func(int64)) (int64, error) {
	resp, err := c.get(ctx, raw, "application/octet-stream")
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, apperr.New("update.http", "status", fmt.Sprint(resp.StatusCode))
	}
	var n int64
	buf := make([]byte, 64<<10)
	last := c.clock()
	for {
		k, rerr := resp.Body.Read(buf)
		if k > 0 {
			if int64(k) > limit-n {
				return n, apperr.New("update.size", "reason", "too-large")
			}
			if _, err := w.Write(buf[:k]); err != nil {
				return n, apperr.Wrap(err, "update.write")
			}
			n += int64(k)
			if now := c.clock(); progress != nil && now.Sub(last) >= progressStep {
				progress(n)
				last = now
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return n, netErr(ctx, rerr)
		}
	}
	// Отмена могла совпасть с концом ответа: сервер закрыл его, увидев
	// оборванное соединение, и чтение кончилось как будто штатно.
	if err := ctx.Err(); err != nil {
		return n, netErr(ctx, err)
	}
	if progress != nil {
		progress(n)
	}
	return n, nil
}
