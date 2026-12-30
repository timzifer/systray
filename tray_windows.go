//go:build windows

package systray

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/png"
	"runtime"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/timzifer/systray/internal/pixels"
	"github.com/timzifer/systray/internal/win32"
)

// The tray's window messages.
const (
	wmDispatch = win32.WM_APP + 1 // run the queued functions
	wmTray     = win32.WM_APP + 2 // notification icon events (NOTIFYICON_VERSION_4)
)

// ui is the one thread all trays of the process live on: a locked goroutine
// with a hidden window and a GetMessage loop. Notification icons send their
// events to the window that registered them, and only the thread owning a
// window receives its messages - which is why it has to be one fixed thread,
// though not the process main thread.
var ui struct {
	once sync.Once
	err  error
	hwnd windows.HWND
	tid  uint32

	taskbarCreated uint32 // registered message: Explorer (re)started

	mu    sync.Mutex
	queue []func()

	// Owned by the UI thread.
	trays  map[uint32]*platformTray
	nextID uint32
}

func startUI() error {
	ui.once.Do(func() {
		if err := win32.Load(); err != nil {
			ui.err = err
			return
		}
		ready := make(chan error, 1)
		go uiThread(ready)
		ui.err = <-ready
	})
	return ui.err
}

func uiThread(ready chan<- error) {
	runtime.LockOSThread() // for good: the window belongs to this thread
	ui.tid = windows.GetCurrentThreadId()
	ui.trays = map[uint32]*platformTray{}

	name, _ := windows.UTF16PtrFromString("TSYTrayWindow")
	var inst windows.Handle
	if err := windows.GetModuleHandleEx(windows.GET_MODULE_HANDLE_EX_FLAG_UNCHANGED_REFCOUNT, nil, &inst); err != nil {
		ready <- fmt.Errorf("systray: GetModuleHandleEx: %w", err)
		return
	}
	wc := win32.WndClassEx{
		Size:      uint32(unsafe.Sizeof(win32.WndClassEx{})),
		WndProc:   windows.NewCallback(wndProc),
		Instance:  inst,
		ClassName: name,
	}
	if r, _, err := win32.RegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
		ready <- fmt.Errorf("systray: RegisterClassExW: %w", err)
		return
	}
	// A hidden top-level window rather than a message-only one: only
	// top-level windows receive the TaskbarCreated broadcast.
	hwnd, _, err := win32.CreateWindowExW.Call(0, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(name)),
		0, 0, 0, 0, 0, 0, 0, uintptr(inst), 0)
	if hwnd == 0 {
		ready <- fmt.Errorf("systray: CreateWindowExW: %w", err)
		return
	}
	ui.hwnd = windows.HWND(hwnd)
	tc, _ := windows.UTF16PtrFromString("TaskbarCreated")
	r, _, _ := win32.RegisterWindowMessageW.Call(uintptr(unsafe.Pointer(tc)))
	ui.taskbarCreated = uint32(r)
	ready <- nil

	var msg win32.Msg
	for {
		r, _, _ := win32.GetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(r) <= 0 {
			return
		}
		_, _, _ = win32.TranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		_, _, _ = win32.DispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}
}

func wndProc(hwnd windows.HWND, msg uint32, wParam, lParam uintptr) uintptr {
	switch {
	case msg == wmDispatch:
		ui.mu.Lock()
		queue := ui.queue
		ui.queue = nil
		ui.mu.Unlock()
		for _, fn := range queue {
			fn()
		}
		return 0
	case msg == wmTray:
		event := uint32(lParam & 0xFFFF)
		id := uint32(lParam>>16) & 0xFFFF
		if p := ui.trays[id]; p != nil {
			// VERSION_4: wParam carries the anchor point, signed 16-bit each.
			at := Point{X: float64(int16(wParam & 0xFFFF)), Y: float64(int16(wParam >> 16 & 0xFFFF))}
			p.event(event, at)
		}
		return 0
	case msg == win32.WM_SETTINGCHANGE || msg == win32.WM_DISPLAYCHANGE || msg == win32.WM_DPICHANGED:
		for _, p := range ui.trays {
			p.redraw()
		}
	case msg == ui.taskbarCreated && msg != 0:
		for _, p := range ui.trays {
			_ = p.add() // nothing to report to; the next restart tries again
		}
		return 0
	}
	r, _, _ := win32.DefWindowProcW.Call(uintptr(hwnd), uintptr(msg), wParam, lParam)
	return r
}

// do runs fn on the UI thread and waits; inline when already there. A panic
// in fn is re-raised in the caller.
func do(fn func()) {
	if windows.GetCurrentThreadId() == ui.tid {
		fn()
		return
	}
	done := make(chan any, 1)
	ui.mu.Lock()
	ui.queue = append(ui.queue, func() {
		defer func() { done <- recover() }()
		fn()
	})
	ui.mu.Unlock()
	_, _, _ = win32.PostMessageW.Call(uintptr(ui.hwnd), wmDispatch, 0, 0)
	if r := <-done; r != nil {
		panic(r)
	}
}

// platformTray is one notification icon. Fields are used on the UI thread
// only.
type platformTray struct {
	t  *Tray
	id uint32

	icon    windows.Handle // HICON, owned
	image   Icon           // what icon was made from,
	look    look           // and for what
	menu    windows.Handle // HMENU, owned (DestroyMenu frees submenus too)
	bitmaps []windows.Handle
	tip     string
	hidden  bool

	handlers map[uint32]func()

	// tracking is set while TrackPopupMenuEx shows the menu. Its modal loop
	// dispatches our messages, so a SetMenu may arrive meanwhile: it is held
	// in pending until the menu has closed, because destroying the open menu
	// would make the returned command ID look up a handler of the new menu
	// (issue #8).
	tracking   bool
	hasPending bool
	pending    []MenuItem

	onClick, onSecondary    func(ClickEvent)
	onMenuOpen, onMenuClose func()
}

func newPlatformTray(t *Tray) (*platformTray, error) {
	if err := startUI(); err != nil {
		return nil, err
	}
	cfg := t.cfg // not shared yet
	p := &platformTray{
		t:           t,
		onClick:     cfg.OnClick,
		onSecondary: cfg.OnSecondaryClick,
		onMenuOpen:  cfg.OnMenuOpen,
		onMenuClose: cfg.OnMenuClose,
	}
	var err error
	do(func() {
		ui.nextID++
		p.id = ui.nextID
		if err = p.applyIcon(cfg.Icon); err != nil {
			return
		}
		p.tip = cfg.Tooltip
		p.applyMenu(cfg.Menu)
		if err = p.add(); err != nil {
			p.release()
			return
		}
		ui.trays[p.id] = p
	})
	if err != nil {
		return nil, err
	}
	return p, nil
}

func (p *platformTray) setIcon(c Config) {
	do(func() {
		if p.applyIcon(c.Icon) == nil {
			_ = p.modify(win32.NIF_ICON)
		}
	})
}

// setTitle: the notification area has no text next to icons.
func (p *platformTray) setTitle(Config) {}

func (p *platformTray) setTooltip(c Config) {
	do(func() {
		p.tip = c.Tooltip
		_ = p.modify(win32.NIF_TIP | win32.NIF_SHOWTIP)
	})
}

func (p *platformTray) setMenu(c Config) { do(func() { p.applyMenu(c.Menu) }) }

func (p *platformTray) setVisible(v bool) {
	do(func() {
		p.hidden = !v
		_ = p.modify(win32.NIF_STATE)
	})
}

func (p *platformTray) bounds() (r Rect, err error) {
	do(func() { r, err = p.iconBounds() })
	return r, err
}

func (p *platformTray) close() {
	do(func() {
		nid := p.nid()
		_, _, _ = win32.ShellNotifyIconW.Call(win32.NIM_DELETE, uintptr(unsafe.Pointer(&nid)))
		delete(ui.trays, p.id)
		p.hasPending, p.pending = false, nil
		p.release()
	})
}

// Everything below runs on the UI thread.

func (p *platformTray) nid() win32.NotifyIconData {
	return win32.NotifyIconData{
		Size: uint32(unsafe.Sizeof(win32.NotifyIconData{})),
		Wnd:  ui.hwnd,
		ID:   p.id,
	}
}

func (p *platformTray) fill(nid *win32.NotifyIconData, flags uint32) {
	nid.Flags = flags
	if flags&win32.NIF_MESSAGE != 0 {
		nid.CallbackMessage = wmTray
	}
	if flags&win32.NIF_ICON != 0 {
		nid.Icon = p.icon
	}
	if flags&win32.NIF_TIP != 0 {
		tip, _ := windows.UTF16FromString(truncate(p.tip, len(nid.Tip)-1))
		copy(nid.Tip[:], tip)
	}
	if flags&win32.NIF_STATE != 0 {
		nid.StateMask = win32.NIS_HIDDEN
		if p.hidden {
			nid.State = win32.NIS_HIDDEN
		}
	}
}

// add registers the icon with the shell, also again after Explorer restarted.
func (p *platformTray) add() error {
	nid := p.nid()
	p.fill(&nid, win32.NIF_MESSAGE|win32.NIF_ICON|win32.NIF_TIP|win32.NIF_SHOWTIP|win32.NIF_STATE)
	if r, _, err := win32.ShellNotifyIconW.Call(win32.NIM_ADD, uintptr(unsafe.Pointer(&nid))); r == 0 {
		return fmt.Errorf("systray: Shell_NotifyIcon(NIM_ADD): %w", err)
	}
	nid.TimeoutOrVersion = win32.NOTIFYICON_VERSION_4
	if r, _, err := win32.ShellNotifyIconW.Call(win32.NIM_SETVERSION, uintptr(unsafe.Pointer(&nid))); r == 0 {
		return fmt.Errorf("systray: Shell_NotifyIcon(NIM_SETVERSION): %w", err)
	}
	return nil
}

func (p *platformTray) modify(flags uint32) error {
	nid := p.nid()
	p.fill(&nid, flags)
	if r, _, err := win32.ShellNotifyIconW.Call(win32.NIM_MODIFY, uintptr(unsafe.Pointer(&nid))); r == 0 {
		return fmt.Errorf("systray: Shell_NotifyIcon(NIM_MODIFY): %w", err)
	}
	return nil
}

func (p *platformTray) release() {
	if p.icon != 0 {
		_, _, _ = win32.DestroyIcon.Call(uintptr(p.icon))
		p.icon = 0
	}
	p.releaseMenu()
}

func (p *platformTray) releaseMenu() {
	if p.menu != 0 {
		_, _, _ = win32.DestroyMenu.Call(uintptr(p.menu))
		p.menu = 0
	}
	for _, b := range p.bitmaps {
		_, _, _ = win32.DeleteObject.Call(uintptr(b))
	}
	p.bitmaps = nil
	p.handlers = nil
}

func smallIconSize() int {
	r, _, _ := win32.GetSystemMetrics.Call(win32.SM_CXSMICON)
	if r == 0 {
		return 16
	}
	return int(r)
}

// look is what an icon in the notification area depends on.
type look struct {
	size  int
	light bool // the taskbar is light
}

func currentLook() look { return look{smallIconSize(), lightTaskbar()} }

// lightTaskbar reads the colour of the taskbar from the user's settings: Windows has no function
// for it. Tests replace it.
var lightTaskbar = func() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, registry.QUERY_VALUE)
	if err != nil {
		return false // before Windows 10 1903, which brought the light one
	}
	defer func() { _ = k.Close() }()
	v, _, err := k.GetIntegerValue("SystemUsesLightTheme")
	return err == nil && v != 0
}

// redraw makes the icon anew if the taskbar has changed its colour or scale.
func (p *platformTray) redraw() {
	if !p.image.IsZero() && p.look != currentLook() && p.applyIcon(p.image) == nil {
		_ = p.modify(win32.NIF_ICON)
	}
}

func (p *platformTray) applyIcon(icon Icon) error {
	var h windows.Handle
	now := currentLook()
	if !icon.IsZero() {
		img, err := decode(icon)
		if err != nil {
			return err
		}
		size := now.size
		bgra := pixels.BGRA(pixels.Fit(icon.tinted(img, now.light), size), size, size, false)
		if h, err = win32.NewIcon(size, bgra); err != nil {
			return fmt.Errorf("systray: %w", err)
		}
	}
	p.image, p.look = icon, now
	if p.icon != 0 {
		_, _, _ = win32.DestroyIcon.Call(uintptr(p.icon))
	}
	p.icon = h
	return nil
}

func decode(icon Icon) (image.Image, error) {
	img, err := png.Decode(bytes.NewReader(icon.png))
	if err != nil {
		return nil, fmt.Errorf("systray: decoding icon: %w", err)
	}
	return img, nil
}

func (p *platformTray) applyMenu(items []MenuItem) {
	if p.tracking {
		p.hasPending, p.pending = true, items
		return
	}
	p.hasPending, p.pending = false, nil
	p.releaseMenu()
	p.handlers = map[uint32]func(){}
	if len(items) > 0 {
		var next uint32
		p.menu = p.buildMenu(items, &next)
	}
}

func (p *platformTray) buildMenu(items []MenuItem, next *uint32) windows.Handle {
	r, _, _ := win32.CreatePopupMenu.Call()
	menu := windows.Handle(r)
	for i, it := range items {
		mii := win32.MenuItemInfo{Size: uint32(unsafe.Sizeof(win32.MenuItemInfo{}))}
		var label *uint16
		if it.IsSeparator() {
			mii.Mask = win32.MIIM_FTYPE
			mii.Type = win32.MFT_SEPARATOR
		} else {
			*next++
			label, _ = windows.UTF16PtrFromString(menuLabel(it.Label))
			mii.Mask = win32.MIIM_FTYPE | win32.MIIM_STRING | win32.MIIM_STATE | win32.MIIM_ID
			mii.Type = win32.MFT_STRING
			mii.TypeData = label
			mii.ID = *next
			if it.Disabled {
				mii.State |= win32.MFS_DISABLED
			}
			if it.Checked {
				mii.State |= win32.MFS_CHECKED
			}
			if len(it.Submenu) > 0 {
				mii.Mask |= win32.MIIM_SUBMENU
				mii.SubMenu = p.buildMenu(it.Submenu, next)
			} else {
				p.handlers[mii.ID] = it.OnClick
			}
			if !it.Icon.IsZero() {
				if bmp, err := menuBitmap(it.Icon); err == nil {
					mii.Mask |= win32.MIIM_BITMAP
					mii.BmpItem = bmp
					p.bitmaps = append(p.bitmaps, bmp)
				}
			}
		}
		_, _, _ = win32.InsertMenuItemW.Call(uintptr(menu), uintptr(i), 1, uintptr(unsafe.Pointer(&mii)))
		runtime.KeepAlive(label)
	}
	return menu
}

// menuBitmap renders a menu item icon: menus draw 32-bit bitmaps with
// premultiplied alpha.
func menuBitmap(icon Icon) (windows.Handle, error) {
	img, err := decode(icon)
	if err != nil {
		return 0, err
	}
	size := smallIconSize()
	return win32.NewBitmap32(size, size, pixels.BGRA(pixels.Fit(img, size), size, size, true))
}

// menuLabel escapes '&', which menus take as the mnemonic prefix.
func menuLabel(s string) string { return strings.ReplaceAll(s, "&", "&&") }

func truncate(s string, maxUTF16 int) string {
	n := 0
	for i, r := range s {
		w := 1
		if r >= 0x10000 {
			w = 2
		}
		if n+w > maxUTF16 {
			return s[:i]
		}
		n += w
	}
	return s
}

func (p *platformTray) event(event uint32, at Point) {
	var button MouseButton
	switch event {
	case win32.NIN_SELECT, win32.NIN_KEYSELECT:
		button = ButtonPrimary
	case win32.WM_CONTEXTMENU:
		button = ButtonSecondary
	default:
		return
	}
	bounds, _ := p.iconBounds()
	click := ClickEvent{Button: button, Position: at, Bounds: bounds}
	handler := p.onClick
	if button == ButtonSecondary {
		handler = p.onSecondary
	}
	if handler != nil {
		p.t.emit(func() { handler(click) })
		return
	}
	p.popUpMenu(at)
}

func (p *platformTray) popUpMenu(at Point) {
	if p.menu == 0 {
		return
	}
	if p.onMenuOpen != nil {
		p.t.emit(p.onMenuOpen)
	}
	// Without the foreground the menu does not close when clicking elsewhere
	// (KB135788); the WM_NULL afterwards lets the next click through.
	_, _, _ = win32.SetForegroundWindow.Call(uintptr(ui.hwnd))
	p.tracking = true
	cmd, _, _ := win32.TrackPopupMenuEx.Call(uintptr(p.menu),
		win32.TPM_RIGHTBUTTON|win32.TPM_RETURNCMD|win32.TPM_NONOTIFY,
		uintptr(int32(at.X)), uintptr(int32(at.Y)), uintptr(ui.hwnd), 0)
	p.tracking = false
	_, _, _ = win32.PostMessageW.Call(uintptr(ui.hwnd), win32.WM_NULL, 0, 0)
	if h := p.handlers[uint32(cmd)]; cmd != 0 && h != nil {
		p.t.emit(h)
	}
	if p.onMenuClose != nil {
		p.t.emit(p.onMenuClose)
	}
	if p.hasPending {
		p.applyMenu(p.pending)
	}
}

var errNoBounds = errors.New("systray: the shell does not report where the icon is (hidden, or in the overflow area)")

func (p *platformTray) iconBounds() (Rect, error) {
	id := win32.NotifyIconIdentifier{
		Size: uint32(unsafe.Sizeof(win32.NotifyIconIdentifier{})),
		Wnd:  ui.hwnd,
		ID:   p.id,
	}
	var r win32.Rect
	hr, _, _ := win32.ShellNotifyIconGetRect.Call(uintptr(unsafe.Pointer(&id)), uintptr(unsafe.Pointer(&r)))
	if hr != 0 {
		return Rect{}, errNoBounds
	}
	return Rect{
		X:      float64(r.Left),
		Y:      float64(r.Top),
		Width:  float64(r.Right - r.Left),
		Height: float64(r.Bottom - r.Top),
	}, nil
}
