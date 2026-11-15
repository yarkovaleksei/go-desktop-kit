//go:build !linux

package updater

import "testing"

func TestReplaceAppImageUnsupported(t *testing.T) {
	m := New(Options{App: "demo", Current: "0.6.0", Format: FormatAppImage, AppImage: "/x/Demo.AppImage"})
	defer m.Close()
	f := failure(m.replaceAppImage("/x/demo-0.7.0-x86_64.AppImage"), "")
	if f.Code != "update.launch" || f.Params["reason"] != "unsupported" {
		t.Errorf("код %+v", f)
	}
	if err := startRelaunch("/x/Demo.AppImage"); err == nil {
		t.Error("перезапуск AppImage вне Linux должен отказывать")
	}
}
