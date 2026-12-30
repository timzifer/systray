//go:build windows

// Package win32 holds the Win32 surface the tray uses: the procedures, as one
// list that Load resolves and checks before the first call (the counterpart
// of the symbols.txt check on macOS), and the structures and constants from
// the Windows headers. Everything goes through x/sys/windows, no cgo.
package win32

import (
	"fmt"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32  = windows.NewLazySystemDLL("user32.dll")
	shell32 = windows.NewLazySystemDLL("shell32.dll")
	gdi32   = windows.NewLazySystemDLL("gdi32.dll")

	AppendMenuW            = user32.NewProc("AppendMenuW")
	CreateIconIndirect     = user32.NewProc("CreateIconIndirect")
	CreatePopupMenu        = user32.NewProc("CreatePopupMenu")
	CreateWindowExW        = user32.NewProc("CreateWindowExW")
	DefWindowProcW         = user32.NewProc("DefWindowProcW")
	DestroyIcon            = user32.NewProc("DestroyIcon")
	DestroyMenu            = user32.NewProc("DestroyMenu")
	DispatchMessageW       = user32.NewProc("DispatchMessageW")
	GetCursorPos           = user32.NewProc("GetCursorPos")
	GetMessageW            = user32.NewProc("GetMessageW")
	GetSystemMetrics       = user32.NewProc("GetSystemMetrics")
	InsertMenuItemW        = user32.NewProc("InsertMenuItemW")
	PostMessageW           = user32.NewProc("PostMessageW")
	RegisterClassExW       = user32.NewProc("RegisterClassExW")
	RegisterWindowMessageW = user32.NewProc("RegisterWindowMessageW")
	SetForegroundWindow    = user32.NewProc("SetForegroundWindow")
	TrackPopupMenuEx       = user32.NewProc("TrackPopupMenuEx")
	TranslateMessage       = user32.NewProc("TranslateMessage")
	ShellNotifyIconW       = shell32.NewProc("Shell_NotifyIconW")
	ShellNotifyIconGetRect = shell32.NewProc("Shell_NotifyIconGetRect")
	CreateBitmap           = gdi32.NewProc("CreateBitmap")
	CreateDIBSection       = gdi32.NewProc("CreateDIBSection")
	DeleteObject           = gdi32.NewProc("DeleteObject")

	procs = []*windows.LazyProc{
		AppendMenuW, CreateIconIndirect, CreatePopupMenu, CreateWindowExW, DefWindowProcW,
		DestroyIcon, DestroyMenu, DispatchMessageW, GetCursorPos, GetMessageW, GetSystemMetrics,
		InsertMenuItemW, PostMessageW, RegisterClassExW, RegisterWindowMessageW, SetForegroundWindow,
		TrackPopupMenuEx, TranslateMessage, ShellNotifyIconW, ShellNotifyIconGetRect,
		CreateBitmap, CreateDIBSection, DeleteObject,
	}

	loadOnce sync.Once
	loadErr  error
)

// Load resolves every procedure of the list. The first call decides.
func Load() error {
	loadOnce.Do(func() {
		var missing []string
		for _, p := range procs {
			if err := p.Find(); err != nil {
				missing = append(missing, p.Name)
			}
		}
		if len(missing) > 0 {
			loadErr = fmt.Errorf("systray: Windows lacks %v", missing)
		}
	})
	return loadErr
}

// Messages and flags (WinUser.h, shellapi.h, wingdi.h).
const (
	WM_NULL          = 0x0000
	WM_DESTROY       = 0x0002
	WM_SETTINGCHANGE = 0x001A
	WM_CONTEXTMENU   = 0x007B
	WM_DISPLAYCHANGE = 0x007E
	WM_DPICHANGED    = 0x02E0
	WM_USER          = 0x0400
	WM_APP           = 0x8000

	NIN_SELECT    = WM_USER + 0
	NIN_KEYSELECT = WM_USER + 1

	NIM_ADD        = 0
	NIM_MODIFY     = 1
	NIM_DELETE     = 2
	NIM_SETVERSION = 4

	NIF_MESSAGE          = 0x01
	NIF_ICON             = 0x02
	NIF_TIP              = 0x04
	NIF_STATE            = 0x08
	NIF_SHOWTIP          = 0x80
	NIS_HIDDEN           = 0x01
	NOTIFYICON_VERSION_4 = 4

	MIIM_STATE    = 0x0001
	MIIM_ID       = 0x0002
	MIIM_SUBMENU  = 0x0004
	MIIM_STRING   = 0x0040
	MIIM_BITMAP   = 0x0080
	MIIM_FTYPE    = 0x0100
	MFT_STRING    = 0x0000
	MFT_SEPARATOR = 0x0800
	MFS_DISABLED  = 0x0003
	MFS_CHECKED   = 0x0008

	TPM_RIGHTBUTTON = 0x0002
	TPM_NONOTIFY    = 0x0080
	TPM_RETURNCMD   = 0x0100

	SM_CXSMICON = 49

	BI_RGB         = 0
	DIB_RGB_COLORS = 0
)

// NotifyIconData is NOTIFYICONDATAW. uTimeout and uVersion are a union in C:
// one field here.
type NotifyIconData struct {
	Size             uint32
	Wnd              windows.HWND
	ID               uint32
	Flags            uint32
	CallbackMessage  uint32
	Icon             windows.Handle
	Tip              [128]uint16
	State            uint32
	StateMask        uint32
	Info             [256]uint16
	TimeoutOrVersion uint32
	InfoTitle        [64]uint16
	InfoFlags        uint32
	GUIDItem         windows.GUID
	BalloonIcon      windows.Handle
}

// NotifyIconIdentifier is NOTIFYICONIDENTIFIER.
type NotifyIconIdentifier struct {
	Size     uint32
	Wnd      windows.HWND
	ID       uint32
	GUIDItem windows.GUID
}

// MenuItemInfo is MENUITEMINFOW.
type MenuItemInfo struct {
	Size      uint32
	Mask      uint32
	Type      uint32
	State     uint32
	ID        uint32
	SubMenu   windows.Handle
	Checked   windows.Handle
	Unchecked windows.Handle
	ItemData  uintptr
	TypeData  *uint16
	Cch       uint32
	BmpItem   windows.Handle
}

// WndClassEx is WNDCLASSEXW.
type WndClassEx struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   windows.Handle
	Icon       windows.Handle
	Cursor     windows.Handle
	Background windows.Handle
	MenuName   *uint16
	ClassName  *uint16
	IconSm     windows.Handle
}

// Msg is MSG.
type Msg struct {
	Wnd     windows.HWND
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      Point
	Private uint32
}

// Point is POINT.
type Point struct{ X, Y int32 }

// Rect is RECT.
type Rect struct{ Left, Top, Right, Bottom int32 }

// IconInfo is ICONINFO.
type IconInfo struct {
	FIcon    int32
	XHotspot uint32
	YHotspot uint32
	HbmMask  windows.Handle
	HbmColor windows.Handle
}

// BitmapInfoHeader is BITMAPINFOHEADER; with no colour table it doubles as
// BITMAPINFO for 32-bit DIBs.
type BitmapInfoHeader struct {
	Size          uint32
	Width         int32
	Height        int32
	Planes        uint16
	BitCount      uint16
	Compression   uint32
	SizeImage     uint32
	XPelsPerMeter int32
	YPelsPerMeter int32
	ClrUsed       uint32
	ClrImportant  uint32
}

// NewBitmap32 creates a top-down 32-bit DIB section holding bgra (w*h*4
// bytes, rows of B, G, R, A). The caller deletes it with DeleteObject.
func NewBitmap32(w, h int, bgra []byte) (windows.Handle, error) {
	bi := BitmapInfoHeader{
		Size:        uint32(unsafe.Sizeof(BitmapInfoHeader{})),
		Width:       int32(w),
		Height:      -int32(h), // negative: top-down rows
		Planes:      1,
		BitCount:    32,
		Compression: BI_RGB,
	}
	var bits unsafe.Pointer
	r, _, err := CreateDIBSection.Call(0, uintptr(unsafe.Pointer(&bi)), DIB_RGB_COLORS, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if r == 0 || bits == nil {
		return 0, fmt.Errorf("CreateDIBSection: %w", err)
	}
	copy(unsafe.Slice((*byte)(bits), w*h*4), bgra)
	return windows.Handle(r), nil
}

// NewIcon creates an HICON from straight-alpha BGRA pixels. The caller
// destroys it with DestroyIcon.
func NewIcon(size int, bgra []byte) (windows.Handle, error) {
	color, err := NewBitmap32(size, size, bgra)
	if err != nil {
		return 0, err
	}
	defer func() { _, _, _ = DeleteObject.Call(uintptr(color)) }()
	// The AND mask is ignored for 32-bit colour with alpha, but must exist;
	// all zeros. Monochrome rows are padded to 16 bits.
	maskBits := make([]byte, (size+15)/16*2*size)
	mask, _, err := CreateBitmap.Call(uintptr(size), uintptr(size), 1, 1, uintptr(unsafe.Pointer(&maskBits[0])))
	if mask == 0 {
		return 0, fmt.Errorf("CreateBitmap: %w", err)
	}
	defer func() { _, _, _ = DeleteObject.Call(mask) }()
	ii := IconInfo{FIcon: 1, HbmMask: windows.Handle(mask), HbmColor: color}
	h, _, err := CreateIconIndirect.Call(uintptr(unsafe.Pointer(&ii)))
	if h == 0 {
		return 0, fmt.Errorf("CreateIconIndirect: %w", err)
	}
	return windows.Handle(h), nil
}
