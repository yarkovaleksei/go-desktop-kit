//go:build linux || windows

package procrun

import (
	"bufio"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestChildDiesWithKilledParent проверяет привязку к жизни приложения: после
// аварийного завершения родителя (Kill, убрать за собой нельзя) программа,
// запущенная им через Exec, не остаётся работать сиротой. На macOS такой
// привязки нет, поэтому тест собирается только для Linux и Windows.
func TestChildDiesWithKilledParent(t *testing.T) {
	parent := startChild(helper("orphan-parent"))
	stdout, err := parent.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := parent.Start(); err != nil {
		t.Fatal(err)
	}
	defer parent.Wait()
	lines := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(stdout).ReadString('\n')
		lines <- line
	}()
	var child int
	select {
	case line := <-lines:
		child, err = strconv.Atoi(strings.TrimSpace(line))
		if err != nil {
			parent.Process.Kill()
			t.Fatalf("pid программы: %q", line)
		}
	case <-time.After(10 * time.Second):
		parent.Process.Kill()
		t.Fatal("родитель не сообщил pid программы")
	}
	if processGone(child) {
		t.Fatal("программа завершилась раньше родителя")
	}
	if err := parent.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	waitGone(t, child, 5*time.Second, "аварийное завершение родителя")
}
