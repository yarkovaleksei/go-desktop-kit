package updater

import "strings"

// ParseSums ищет сумму SHA-256 файла name в тексте формата sha256sum и
// shasum -a 256: строки «<hex>  <имя>», имя может начинаться с «*» (двоичный
// режим), строки могут кончаться на «\r». Сумма возвращается строчными
// буквами. ok=false, если записи нет, если запись для name не содержит
// 64 шестнадцатеричных знаков или если name встречается больше одного раза:
// неоднозначный файл сумм не годится для сверки.
func ParseSums(text, name string) (sum string, ok bool) {
	for line := range strings.Lines(text) {
		f := strings.Fields(line)
		if len(f) != 2 || strings.TrimPrefix(f[1], "*") != name {
			continue
		}
		if sum != "" || !isHexSHA256(f[0]) {
			return "", false
		}
		sum = strings.ToLower(f[0])
	}
	return sum, sum != ""
}

func isHexSHA256(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, r := range s {
		if !strings.ContainsRune("0123456789abcdefABCDEF", r) {
			return false
		}
	}
	return true
}
