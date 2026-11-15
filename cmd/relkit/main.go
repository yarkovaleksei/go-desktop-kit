// Command relkit собирает выпуск приложения для GitHub Releases под именами из updater.Naming.
//
// Проект подключает инструмент директивой tool в go.mod и вызывает его
// как `go tool relkit <команда>`. Список команд — `relkit -help`, флаги
// команды — `relkit <команда> -help`. Логика — в пакете release; здесь
// только разбор флагов.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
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
