package systray

import (
	"image"
	"image/color"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/timzifer/systray/internal/win32"
)

// The tests here put an icon into the notification area and open its menu, so they run only with
// SYSTRAY_SHOW=1. They send the window the messages of the shell and the keyboard, and move no
// mouse.
func showTray(t *testing.T, cfg Config) (*Tray, *events) {
	t.Helper()
	if os.Getenv("SYSTRAY_SHOW") == "" {
		t.Skip("shows a tray icon: set SYSTRAY_SHOW=1")
	}
	e := &events{}
	img := image.NewNRGBA(image.Rect(0, 0, 32, 32))
	for i := range 32 * 16 {
		img.Set(i%32, i/32, color.NRGBA{R: 0xff, A: 0xff})
	}
	icon, err := IconImage(img)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Icon = icon.Template()
	cfg.OnMenuOpen = func() { e.add("open") }
	cfg.OnMenuClose = func() { e.add("close") }
	tray, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tray.Close() })
	return tray, e
}

type events struct {
	mu  sync.Mutex
	all []string
}

func (e *events) add(s string) { e.mu.Lock(); e.all = append(e.all, s); e.mu.Unlock() }

func (e *events) want(t *testing.T, what string, want ...string) {
	t.Helper()
	time.Sleep(300 * time.Millisecond)
	e.mu.Lock()
	defer e.mu.Unlock()
	if !slices.Equal(e.all, want) {
		t.Errorf("%s: %q, want %q", what, e.all, want)
	}
	e.all = nil
}

// shell sends what the shell sends for the icon of tray.
func shell(tray *Tray, event uint32, x, y uint16) {
	_, _, _ = win32.PostMessageW.Call(uintptr(ui.hwnd), wmTray, uintptr(y)<<16|uintptr(x), uintptr(tray.p.id)<<16|uintptr(event))
}

func press(keys ...uintptr) {
	for _, k := range keys {
		time.Sleep(200 * time.Millisecond)
		const keyDown, keyUp = 0x100, 0x101
		_, _, _ = win32.PostMessageW.Call(uintptr(ui.hwnd), keyDown, k, 1)
		_, _, _ = win32.PostMessageW.Call(uintptr(ui.hwnd), keyUp, k, 0xC0000001)
	}
}

const vkReturn, vkEscape, vkRight, vkDown = 0x0D, 0x1B, 0x27, 0x28

func TestMenu(t *testing.T) {
	var e *events
	item := func(label string) MenuItem { return MenuItem{Label: label, OnClick: func() { e.add(label) }} }
	tray, ev := showTray(t, Config{Tooltip: "systray test"})
	e = ev
	off := item("off")
	off.Disabled = true
	if err := tray.SetMenu([]MenuItem{item("one"), Separator(), off, {Label: "more", Submenu: []MenuItem{item("two & a half")}}}); err != nil {
		t.Fatal(err)
	}
	shell(tray, win32.WM_CONTEXTMENU, 300, 300)
	press(vkDown, vkReturn)
	e.want(t, "the first item", "open", "one", "close")
	shell(tray, win32.NIN_SELECT, 300, 300)
	press(vkEscape)
	e.want(t, "Escape", "open", "close")
	shell(tray, win32.WM_CONTEXTMENU, 300, 300)
	press(vkDown, vkDown, vkDown, vkRight, vkReturn)
	e.want(t, "an item in the submenu", "open", "two & a half", "close")

	// A menu that is set while one is open takes its place once that has closed.
	shell(tray, win32.WM_CONTEXTMENU, 300, 300)
	time.Sleep(200 * time.Millisecond)
	if err := tray.SetMenu([]MenuItem{item("new")}); err != nil {
		t.Fatal(err)
	}
	press(vkDown, vkReturn)
	e.want(t, "the menu that was open", "open", "one", "close")
	shell(tray, win32.WM_CONTEXTMENU, 300, 300)
	press(vkDown, vkReturn)
	e.want(t, "the new menu", "open", "new", "close")
}

func TestClicks(t *testing.T) {
	var e *events
	clicks := make(chan ClickEvent, 9)
	tray, ev := showTray(t, Config{
		Menu:    []MenuItem{{Label: "one", OnClick: func() { e.add("one") }}},
		OnClick: func(c ClickEvent) { clicks <- c },
	})
	e = ev
	left := -200 // a screen to the left of the first
	shell(tray, win32.NIN_SELECT, uint16(left), 20)
	select {
	case c := <-clicks:
		if c.Button != ButtonPrimary || c.Position != (Point{X: -200, Y: 20}) {
			t.Errorf("the click is %+v", c)
		}
	case <-time.After(time.Second):
		t.Error("no click")
	}
	shell(tray, win32.WM_CONTEXTMENU, 300, 300)
	press(vkEscape)
	e.want(t, "the secondary click", "open", "close")
}

// TestLook: a template icon is drawn anew when the taskbar changes its colour.
func TestLook(t *testing.T) {
	tray, _ := showTray(t, Config{})
	light := true
	was := lightTaskbar
	do(func() { lightTaskbar = func() bool { return light } })
	t.Cleanup(func() { do(func() { lightTaskbar = was }) })
	send := windows.NewLazySystemDLL("user32.dll").NewProc("SendMessageW") // this message cannot be posted
	changed := func() (l look, icon uintptr) {
		_, _, _ = send.Call(uintptr(ui.hwnd), win32.WM_SETTINGCHANGE, 0, 0)
		do(func() { l, icon = tray.p.look, uintptr(tray.p.icon) })
		return l, icon
	}
	l, i := changed()
	if !l.light {
		t.Errorf("on a light taskbar the look is %+v", l)
	}
	if l2, i2 := changed(); l2 != l || i2 != i {
		t.Error("the icon was drawn anew although nothing had changed")
	}
	do(func() { light = false })
	if l, _ := changed(); l.light {
		t.Errorf("on a dark taskbar the look is %+v", l)
	}
	for _, f := range []func() error{tray.Hide, tray.Show, func() error { return tray.SetTooltip("ü") }} {
		if err := f(); err != nil {
			t.Error(err)
		}
	}
}
