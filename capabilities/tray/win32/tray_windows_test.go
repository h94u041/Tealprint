package win32

import (
	"os"
	"testing"
	"time"
)

// Puts a real icon in the tray for a moment: run with TEALPRINT_TRAY_TEST=1.
func TestShowNotifyHide(t *testing.T) {
	if os.Getenv("TEALPRINT_TRAY_TEST") == "" {
		t.Skip("set TEALPRINT_TRAY_TEST=1 to show a real tray icon")
	}
	tr := &Tray{}
	if err := tr.Show("TealPrint（測試）", func() {}, func() {}); err != nil {
		t.Fatal(err)
	}
	if err := tr.Show("TealPrint（測試）", func() {}, func() {}); err != nil {
		t.Fatal("a second Show failed:", err)
	}
	tr.Notify("TealPrint", "系統匣測試")
	time.Sleep(time.Second)
	tr.Hide()
	if err := tr.Show("TealPrint（測試）", func() {}, func() {}); err != nil {
		t.Fatal("showing again after Hide failed:", err)
	}
	tr.Hide()
}
