//go:build windows

package win32

import (
	"testing"
	"unsafe"
)

func TestLoad(t *testing.T) {
	if err := Load(); err != nil {
		t.Fatal(err)
	}
}

// TestStructSizes pins the layouts to the 64-bit Windows headers.
func TestStructSizes(t *testing.T) {
	if unsafe.Sizeof(uintptr(0)) != 8 {
		t.Skip("sizes are for 64-bit Windows")
	}
	for name, c := range map[string][2]uintptr{
		"NOTIFYICONDATAW":      {unsafe.Sizeof(NotifyIconData{}), 976},
		"NOTIFYICONIDENTIFIER": {unsafe.Sizeof(NotifyIconIdentifier{}), 40},
		"MENUITEMINFOW":        {unsafe.Sizeof(MenuItemInfo{}), 80},
		"WNDCLASSEXW":          {unsafe.Sizeof(WndClassEx{}), 80},
		"MSG":                  {unsafe.Sizeof(Msg{}), 48},
		"ICONINFO":             {unsafe.Sizeof(IconInfo{}), 32},
		"BITMAPINFOHEADER":     {unsafe.Sizeof(BitmapInfoHeader{}), 40},
	} {
		if c[0] != c[1] {
			t.Errorf("%s: %d bytes, want %d", name, c[0], c[1])
		}
	}
}
