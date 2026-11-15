package updater

import (
	"strings"
	"testing"
)

func TestParseSums(t *testing.T) {
	const a = "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"
	const b = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	sums := a + "  demo_1.0.0_amd64.deb\n" + // sha256sum, текстовый режим
		b + " *demo-1.0.0.x86_64.rpm\n" + // shasum -a 256 -b, двоичный режим
		strings.ToUpper(a) + "  demo-1.0.0-x86_64.AppImage\r\n" + // CRLF и заглавные
		"\n" +
		"# комментарий\n" +
		b + "  demo-1.0.0-x86_64.pkg.tar.zst" // без перевода строки в конце
	for _, tt := range []struct {
		name, text, file, want string
		ok                     bool
	}{
		{"sha256sum", sums, "demo_1.0.0_amd64.deb", a, true},
		{"префикс *", sums, "demo-1.0.0.x86_64.rpm", b, true},
		{"\\r и заглавные", sums, "demo-1.0.0-x86_64.AppImage", a, true},
		{"последняя строка без \\n", sums, "demo-1.0.0-x86_64.pkg.tar.zst", b, true},
		{"записи нет", sums, "other.deb", "", false},
		{"часть имени не совпадение", sums, "demo", "", false},
		{"имя со звёздочкой не совпадение", sums, "*demo_1.0.0_amd64.deb", "", false},
		{"пустой файл", "", "demo_1.0.0_amd64.deb", "", false},
		{"повтор имени", a + "  x.deb\n" + a + "  x.deb\n", "x.deb", "", false},
		{"повтор с другой суммой", a + "  x.deb\n" + b + " *x.deb\n", "x.deb", "", false},
		{"не шестнадцатеричная сумма", strings.Repeat("z", 64) + "  x.deb\n", "x.deb", "", false},
		{"короткая сумма", "00  x.deb\n", "x.deb", "", false},
		{"длинная сумма", a + "00  x.deb\n", "x.deb", "", false},
		{"плохая запись перед хорошей", "00  x.deb\n" + a + "  x.deb\n", "x.deb", "", false},
		{"лишнее поле", a + "  x.deb extra\n", "x.deb", "", false},
		{"чужие плохие строки не мешают", "мусор\n00  y.deb\n" + a + "  x.deb\n", "x.deb", a, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := ParseSums(tt.text, tt.file)
			if got != tt.want || ok != tt.ok {
				t.Errorf("ParseSums: %q %v, ждали %q %v", got, ok, tt.want, tt.ok)
			}
		})
	}
}
