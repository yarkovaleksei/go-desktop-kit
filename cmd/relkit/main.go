// Command relkit собирает выпуск приложения для GitHub Releases под именами из updater.Naming.
//
// Проект подключает инструмент директивой tool в go.mod и вызывает его
// как `go tool relkit <команда>`. Список команд — `relkit -help`, флаги
// команды — `relkit <команда> -help`. Логика — в пакете release; здесь
// только разбор флагов.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"

	"github.com/yarkovaleksei/go-desktop-kit/release"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// command — подкоманда relkit.
type command struct {
	name    string
	summary string
	run     func(args []string, stdout, stderr io.Writer) int
}

func commands() []command {
	return []command{
		{"collect", "найти собранные пакеты системы, назвать их по updater.Naming и записать SHA256SUMS-<os>.txt", runCollect},
		{"names", "напечатать полный состав выпуска: пакеты и файлы сумм", runNames},
		{"plan", "только чтение: прежний выпуск, коммиты с него, чистота дерева, HEAD на сервере, CI, следующая версия", runPlan},
		{"verify", "сверить вложения выпуска с полным составом по digest из GitHub API, не скачивая пакеты", runVerify},
		{"promote", "verify, публикация черновика как latest, повторный verify", runPromote},
	}
}

// run разбирает аргументы и возвращает код выхода: 0 — успех, 1 — ошибка
// выполнения, 2 — неверные аргументы.
func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		usage(stderr)
		return 2
	}
	switch args[0] {
	case "-h", "-help", "--help", "help":
		usage(stdout)
		return 0
	}
	for _, c := range commands() {
		if c.name == args[0] {
			return c.run(args[1:], stdout, stderr)
		}
	}
	fmt.Fprintf(stderr, "relkit: неизвестная команда %q\n\n", args[0])
	usage(stderr)
	return 2
}

func usage(w io.Writer) {
	fmt.Fprintln(w, "Использование: relkit <команда> [флаги]")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Команды:")
	for _, c := range commands() {
		fmt.Fprintf(w, "  %-8s %s\n", c.name, c.summary)
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Флаги команды: relkit <команда> -help")
}

// newFlags — набор флагов команды, который пишет справку и ошибки в stderr.
func newFlags(name string, stderr io.Writer) *flag.FlagSet {
	fs := flag.NewFlagSet("relkit "+name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	return fs
}

// parse разбирает флаги; ok=false — выйти с кодом code.
func parse(fs *flag.FlagSet, args []string) (code int, ok bool) {
	err := fs.Parse(args)
	switch {
	case errors.Is(err, flag.ErrHelp):
		return 0, false
	case err != nil:
		return 2, false
	case fs.NArg() > 0:
		fmt.Fprintf(fs.Output(), "%s: лишние аргументы: %s\n", fs.Name(), strings.Join(fs.Args(), " "))
		return 2, false
	}
	return 0, true
}

// fail печатает ошибку выполнения.
func fail(stderr io.Writer, name string, err error) int {
	fmt.Fprintf(stderr, "relkit %s: %v\n", name, err)
	return 1
}

func runCollect(args []string, stdout, stderr io.Writer) int {
	fs := newFlags("collect", stderr)
	app := fs.String("app", "", "имя приложения в именах файлов")
	goos := fs.String("os", "", "система: linux, darwin или windows")
	version := fs.String("version", "", "версия X.Y.Z без v")
	from := fs.String("from", "bin", "каталог с собранными пакетами")
	to := fs.String("to", "dist", "каталог выпуска")
	formats := fs.String("formats", "", "форматы через запятую; по умолчанию все форматы системы")
	if code, ok := parse(fs, args); !ok {
		return code
	}
	fmts, err := release.ParseFormats(*formats)
	if err != nil {
		return fail(stderr, "collect", err)
	}
	assets, err := release.Collect(release.CollectOptions{
		App: *app, Version: *version, GOOS: *goos, Formats: fmts, From: *from, To: *to,
	})
	if err != nil {
		return fail(stderr, "collect", err)
	}
	for _, a := range assets {
		fmt.Fprintf(stdout, "%s  %s\n", a.SHA256, filepath.ToSlash(filepath.Join(*to, a.Name)))
	}
	return 0
}

func runNames(args []string, stdout, stderr io.Writer) int {
	fs := newFlags("names", stderr)
	app := fs.String("app", "", "имя приложения в именах файлов")
	version := fs.String("version", "", "версия X.Y.Z без v")
	formats := fs.String("formats", "", "форматы через запятую; по умолчанию все семь")
	if code, ok := parse(fs, args); !ok {
		return code
	}
	fmts, err := release.ParseFormats(*formats)
	if err != nil {
		return fail(stderr, "names", err)
	}
	names, err := release.Names(*app, *version, fmts)
	if err != nil {
		return fail(stderr, "names", err)
	}
	for _, n := range names {
		fmt.Fprintln(stdout, n)
	}
	return 0
}

// interrupt — context, который отменяет Ctrl+C.
func interrupt() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt)
}

func runPlan(args []string, stdout, stderr io.Writer) int {
	fs := newFlags("plan", stderr)
	repo := fs.String("repo", "", "репозиторий owner/name")
	workflow := fs.String("workflow", "check", "имя workflow проверок")
	dir := fs.String("dir", ".", "рабочая копия Git")
	if code, ok := parse(fs, args); !ok {
		return code
	}
	ctx, stop := interrupt()
	defer stop()
	r, err := release.Plan(ctx, release.GH{Repo: *repo}, release.Git{Dir: *dir}, release.PlanOptions{Repo: *repo, Workflow: *workflow})
	if err != nil {
		return fail(stderr, "plan", err)
	}
	branch := r.Branch
	if branch == "" {
		branch = "нет: HEAD отсоединён"
	}
	fmt.Fprintf(stdout, "Ветка: %s\nHEAD: %s\n", branch, r.Head)
	if r.Clean() {
		fmt.Fprintln(stdout, "Дерево: чистое")
	} else {
		fmt.Fprintf(stdout, "Дерево: изменено (%d)\n", len(r.Dirty))
		for _, l := range r.Dirty {
			fmt.Fprintf(stdout, "  %s\n", l)
		}
	}
	switch {
	case r.Branch == "":
	case r.RemoteHead == "":
		fmt.Fprintf(stdout, "На сервере: ветки origin/%s нет\n", r.Branch)
	case r.Pushed():
		fmt.Fprintf(stdout, "На сервере: origin/%s совпадает с HEAD\n", r.Branch)
	default:
		fmt.Fprintf(stdout, "На сервере: origin/%s = %s, не HEAD\n", r.Branch, r.RemoteHead)
	}
	if r.Previous == "" {
		fmt.Fprintln(stdout, "Прежний выпуск: нет")
	} else {
		fmt.Fprintf(stdout, "Прежний выпуск: %s\n", r.Previous)
	}
	if r.Previous != "" && !r.PreviousInGit {
		fmt.Fprintf(stdout, "Коммиты: тега %s нет в локальном Git, выполните git fetch --tags origin\n", r.Previous)
	} else {
		fmt.Fprintf(stdout, "Коммиты с прежнего выпуска (%d):\n", len(r.Commits))
		for _, c := range r.Commits {
			fmt.Fprintf(stdout, "  %s %s\n", c.Hash[:min(12, len(c.Hash))], c.Subject)
		}
	}
	fmt.Fprintf(stdout, "CI (%s) на HEAD: %s", *workflow, r.CI)
	if r.CIRun.URL != "" {
		fmt.Fprintf(stdout, " %s", r.CIRun.URL)
	}
	fmt.Fprintln(stdout)
	if len(r.Drafts) > 0 {
		fmt.Fprintf(stdout, "Черновики: %s\n", strings.Join(r.Drafts, ", "))
	}
	fmt.Fprintf(stdout, "Предлагаемая версия: %s\n", r.Next)
	ready := "нет"
	if r.Ready() {
		ready = "да"
	}
	fmt.Fprintf(stdout, "Готово к выпуску: %s\n", ready)
	return 0
}

// verifyFlags — флаги verify и promote.
func verifyFlags(name string, stderr io.Writer) (*flag.FlagSet, func() (release.VerifyOptions, error)) {
	fs := newFlags(name, stderr)
	app := fs.String("app", "", "имя приложения в именах файлов")
	repo := fs.String("repo", "", "репозиторий owner/name")
	version := fs.String("version", "", "версия X.Y.Z без v")
	formats := fs.String("formats", "", "полный состав выпуска через запятую; по умолчанию все семь форматов")
	return fs, func() (release.VerifyOptions, error) {
		fmts, err := release.ParseFormats(*formats)
		return release.VerifyOptions{App: *app, Repo: *repo, Version: *version, Formats: fmts}, err
	}
}

// printReport печатает сверку: строка на файл и итог.
func printReport(w io.Writer, r release.VerifyReport) {
	width := 0
	for _, f := range r.Files {
		width = max(width, len(f.Name))
	}
	for _, e := range r.Extra {
		width = max(width, len(e))
	}
	for _, f := range r.Files {
		res := "ok"
		if f.Problem != "" {
			res = f.Problem
		}
		fmt.Fprintf(w, "%-*s  %s\n", width, f.Name, res)
	}
	for _, e := range r.Extra {
		fmt.Fprintf(w, "%-*s  лишний файл\n", width, e)
	}
	state := "нет"
	switch {
	case r.Found && r.Draft:
		state = "черновик"
	case r.Found:
		state = "опубликован"
	}
	if r.Prerelease {
		state += ", пререлиз"
	}
	verdict := "сверка не пройдена"
	if r.OK() {
		verdict = "сверка пройдена"
	}
	fmt.Fprintf(w, "Выпуск %s: %s; %s\n", r.Tag, state, verdict)
}

func runVerify(args []string, stdout, stderr io.Writer) int {
	fs, opts := verifyFlags("verify", stderr)
	if code, ok := parse(fs, args); !ok {
		return code
	}
	o, err := opts()
	if err != nil {
		return fail(stderr, "verify", err)
	}
	ctx, stop := interrupt()
	defer stop()
	r, err := release.Verify(ctx, release.GH{Repo: o.Repo}, o)
	if err != nil {
		return fail(stderr, "verify", err)
	}
	printReport(stdout, r)
	if !r.OK() {
		return 1
	}
	return 0
}

func runPromote(args []string, stdout, stderr io.Writer) int {
	fs, opts := verifyFlags("promote", stderr)
	if code, ok := parse(fs, args); !ok {
		return code
	}
	o, err := opts()
	if err != nil {
		return fail(stderr, "promote", err)
	}
	ctx, stop := interrupt()
	defer stop()
	before, after, err := release.Promote(ctx, release.GH{Repo: o.Repo}, o)
	if before.Tag != "" {
		fmt.Fprintln(stdout, "До публикации:")
		printReport(stdout, before)
	}
	if after.Tag != "" {
		fmt.Fprintln(stdout, "После публикации:")
		printReport(stdout, after)
	}
	if err != nil {
		return fail(stderr, "promote", err)
	}
	return 0
}
