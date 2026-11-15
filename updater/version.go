package updater

import (
	"regexp"
	"strconv"
)

// semver — версия: X.Y.Z, необязательные «v» в начале и хвост после дефиса.
var semver = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)(-.*)?$`)

// describe — хвост git describe после тега: «-3-gabc123», «-dirty» или оба.
// Такая сборка сделана из кода после выпуска X.Y.Z и не младше его (D-045).
var describe = regexp.MustCompile(`^(-\d+-g[0-9a-f]+)?(-dirty)?$`)

type version struct {
	n    [3]int
	tail string // хвост после X.Y.Z вместе с дефисом
}

// pre — пререлиз (-dev, -rc1): младше X.Y.Z без хвоста.
func (v version) pre() bool { return v.tail != "" && !describe.MatchString(v.tail) }

func parseVersion(s string) (version, bool) {
	m := semver.FindStringSubmatch(s)
	if m == nil {
		return version{}, false
	}
	var v version
	for i := range 3 {
		n, err := strconv.Atoi(m[i+1])
		if err != nil {
			return version{}, false
		}
		v.n[i] = n
	}
	v.tail = m[4]
	return v, true
}

// Newer сообщает, что выпуск latest новее текущей сборки current. Части
// сравниваются как числа. Выпуск с хвостом или непонятный выпуск новым не
// считается. Сборка с непонятной версией считается старше любого выпуска:
// лучше предложить обновление, чем молча остаться на неизвестной версии.
func Newer(latest, current string) bool {
	l, ok := parseVersion(latest)
	if !ok || l.tail != "" {
		return false
	}
	c, ok := parseVersion(current)
	if !ok {
		return true
	}
	for i := range 3 {
		if l.n[i] != c.n[i] {
			return l.n[i] > c.n[i]
		}
	}
	return c.pre()
}
