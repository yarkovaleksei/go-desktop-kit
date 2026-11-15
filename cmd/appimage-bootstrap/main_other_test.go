//go:build !linux

package main

import "testing"

// TestRunOtherOS: вне Linux загрузчик ничего не делает и сообщает об ошибке.
func TestRunOtherOS(t *testing.T) {
	if got := run([]string{setupFlag}); got != 1 {
		t.Errorf("код %d", got)
	}
}
