package release

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/yarkovaleksei/go-desktop-kit/updater"
)

// VerifyOptions — какой выпуск сверять.
type VerifyOptions struct {
	App     string
	Repo    string           // owner/name
	Version string           // X.Y.Z без «v»
	Formats []updater.Format // полный состав; пусто — все семь форматов
}

// FileCheck — итог сверки одного файла выпуска; пустой Problem — файл в порядке.
type FileCheck struct {
	Name    string
	Problem string
}

// VerifyReport — итог сверки выпуска.
type VerifyReport struct {
	Tag        string
	Found      bool
	Draft      bool
	Prerelease bool
	Files      []FileCheck // ожидаемый состав по порядку updater.Naming.All
	Extra      []string    // вложения сверх состава
}

// OK — выпуск полный и сверен: есть, не пререлиз, у всех файлов нет
// проблем, лишних нет.
func (r VerifyReport) OK() bool {
	if !r.Found || r.Prerelease || len(r.Extra) > 0 {
		return false
	}
	for _, f := range r.Files {
		if f.Problem != "" {
			return false
		}
	}
	return true
}

// Problems — все проблемы одной строкой на каждую.
func (r VerifyReport) Problems() []string {
	var out []string
	if !r.Found {
		return []string{"выпуска " + r.Tag + " нет"}
	}
	if r.Prerelease {
		out = append(out, "выпуск помечен пререлизом: обновление его не увидит")
	}
	for _, f := range r.Files {
		if f.Problem != "" {
			out = append(out, f.Name+": "+f.Problem)
		}
	}
	for _, e := range r.Extra {
		out = append(out, e+": лишний файл")
	}
	return out
}

// Verify сверяет вложения выпуска v<Version> с полным составом по метаданным
// GitHub API: каждый файл есть, его state — uploaded, у него есть digest
// SHA-256, digest пакета равен сумме из SHA256SUMS-<os>.txt того же выпуска,
// а digest файла сумм — его содержимому; лишних файлов нет. У
// опубликованного выпуска адрес файла обязан быть адресом по тегу — его
// требует updater. Пакеты не скачиваются: GitHub считает digest сам.
//
// Ошибка — только сбой доступа к GitHub; расхождения — в отчёте.
func Verify(ctx context.Context, gh GitHub, o VerifyOptions) (VerifyReport, error) {
	if err := CheckRepo(o.Repo); err != nil {
		return VerifyReport{}, err
	}
	names, err := Names(o.App, o.Version, o.Formats)
	if err != nil {
		return VerifyReport{}, err
	}
	report := VerifyReport{Tag: "v" + o.Version}
	releases, err := gh.Releases(ctx)
	if err != nil {
		return report, err
	}
	var rel *Release
	for i := range releases {
		if releases[i].TagName == report.Tag {
			rel = &releases[i]
			break
		}
	}
	if rel == nil {
		for _, n := range names {
			report.Files = append(report.Files, FileCheck{n, "нет в выпуске"})
		}
		return report, nil
	}
	report.Found, report.Draft, report.Prerelease = true, rel.Draft, rel.Prerelease

	assets := map[string]Asset{}
	for _, a := range rel.Assets {
		assets[a.Name] = a
	}
	expected := map[string]bool{}
	for _, n := range names {
		expected[n] = true
	}
	for _, a := range rel.Assets {
		if !expected[a.Name] {
			report.Extra = append(report.Extra, a.Name)
		}
	}
	sort.Strings(report.Extra)

	// Сначала файлы сумм: по ним сверяются пакеты.
	sums := map[string]string{} // имя файла сумм → содержимое
	sumsProblem := map[string]string{}
	problems := map[string]string{}
	for _, n := range names {
		if !strings.HasPrefix(n, "SHA256SUMS-") {
			continue
		}
		a, ok := assets[n]
		problem := basicProblem(a, ok)
		if problem == "" {
			data, err := gh.Download(ctx, a.ID)
			if err != nil {
				return report, fmt.Errorf("файл сумм %s: %w", n, err)
			}
			if h := sha256.Sum256(data); "sha256:"+hex.EncodeToString(h[:]) != strings.ToLower(a.Digest) {
				problem = "digest не совпадает с содержимым"
			} else {
				sums[n] = string(data)
			}
		}
		problems[n], sumsProblem[n] = problem, problem
	}

	naming := updater.Naming{App: o.App}
	formats := o.Formats
	if len(formats) == 0 {
		formats = updater.Formats()
	}
	for _, f := range formats {
		n, _ := naming.Asset(o.Version, f)
		a, ok := assets[n]
		problem := basicProblem(a, ok)
		if problem == "" {
			sumsName := naming.Sums(f)
			text, have := sums[sumsName]
			switch want, listed := updater.ParseSums(text, n); {
			case !have:
				problem = "не сверить: " + sumsName + ": " + sumsProblem[sumsName]
			case !listed:
				problem = "нет в " + sumsName
			case "sha256:"+want != strings.ToLower(a.Digest):
				problem = "digest не совпадает с " + sumsName
			}
		}
		problems[n] = problem
	}

	page := "https://github.com/" + o.Repo + "/releases/download/" + report.Tag + "/"
	for _, n := range names {
		problem := problems[n]
		if a, ok := assets[n]; problem == "" && ok && !rel.Draft && a.URL != page+n {
			problem = "адрес не по тегу: " + a.URL
		}
		report.Files = append(report.Files, FileCheck{n, problem})
	}
	return report, nil
}

// basicProblem — проверки, не зависящие от сумм: файл есть, загружен до
// конца, у него есть digest SHA-256.
func basicProblem(a Asset, ok bool) string {
	digest, isSHA := strings.CutPrefix(strings.ToLower(a.Digest), "sha256:")
	switch {
	case !ok:
		return "нет в выпуске"
	case a.State != "uploaded":
		return "state=" + a.State
	case !isSHA || len(digest) != 64 || strings.Trim(digest, "0123456789abcdef") != "":
		return "нет digest SHA-256 в API"
	}
	return ""
}

// ErrNotVerified — сверка выпуска не пройдена; отчёт возвращается рядом.
var ErrNotVerified = errors.New("сверка выпуска не пройдена")

// Promote публикует черновик выпуска как latest только после полной сверки
// и сверяет его ещё раз после публикации: у опубликованного выпуска другие
// адреса файлов. Возвращает отчёты до и после; при непройденной сверке до
// публикации after пуст, а выпуск не меняется.
func Promote(ctx context.Context, gh GitHub, o VerifyOptions) (before, after VerifyReport, err error) {
	before, err = Verify(ctx, gh, o)
	if err != nil {
		return before, after, err
	}
	if !before.OK() {
		return before, after, fmt.Errorf("%w до публикации: %s", ErrNotVerified, strings.Join(before.Problems(), "; "))
	}
	if err := gh.Publish(ctx, before.Tag); err != nil {
		return before, after, err
	}
	after, err = Verify(ctx, gh, o)
	if err != nil {
		return before, after, err
	}
	if !after.OK() {
		return before, after, fmt.Errorf("%w после публикации: %s", ErrNotVerified, strings.Join(after.Problems(), "; "))
	}
	if after.Draft {
		return before, after, fmt.Errorf("%w после публикации: выпуск остался черновиком", ErrNotVerified)
	}
	return before, after, nil
}
