// Package systray puts an icon with a menu into the system tray (the menu bar
// extras on macOS, the notification area on Windows, StatusNotifierItem on
// Linux and the BSDs). It builds without cgo.
//
// Trays are values: New creates one, Close removes it, and a process may hold
// several. The package starts no event loop of its own unless asked to: in a
// program that already runs one (a GUI toolkit, a browser engine) New is all
// it takes. A program that is nothing but a tray icon calls Run from main.
//
// Callbacks run on a goroutine owned by the tray, one at a time and in order,
// never on the UI thread; Tray methods may be called from them.
package systray

import (
	"context"
	"errors"
	"sync"

	"github.com/timzifer/systray/internal/eventq"
)

var (
	// ErrUnsupported is returned by New on platforms without an
	// implementation yet.
	ErrUnsupported = errors.New("systray: not supported on this platform yet")
	// ErrNotMainThread is returned by Run on macOS when it is not called from
	// the main thread. Lock the main goroutine in an init function of package
	// main: func init() { runtime.LockOSThread() }.
	ErrNotMainThread = errors.New("systray: Run must be called on the main thread")
	// ErrNoMainLoop is returned by New on macOS when nobody runs the main run
	// loop: neither a host toolkit nor Run.
	ErrNoMainLoop = errors.New("systray: the main run loop is not running (call systray.Run from main, or create the tray after your toolkit started)")
	// ErrClosed is returned by methods of a closed Tray.
	ErrClosed = errors.New("systray: tray is closed")
)

// Config describes a tray icon. Only one of Icon and Title needs to be set;
// macOS shows both, the other platforms show the icon.
type Config struct {
	Icon    Icon
	Title   string
	Tooltip string
	Menu    []MenuItem

	// OnClick handles the primary click. When nil, any click opens the menu.
	OnClick func(ClickEvent)
	// OnSecondaryClick handles the secondary click when OnClick is set. When
	// nil, the secondary click opens the menu.
	OnSecondaryClick func(ClickEvent)
	// OnMenuOpen runs each time the menu is about to open.
	OnMenuOpen func()
	// OnMenuClose runs each time the menu has closed, after the handler of
	// a chosen item has been queued. On Linux the host reports both, in the
	// order it likes, and a host may not report the closing at all.
	OnMenuClose func()
}

// MouseButton says which button triggered a ClickEvent.
type MouseButton int

const (
	ButtonPrimary MouseButton = iota
	ButtonSecondary
)

// Point is a screen position with a top-left origin on the primary screen.
// Units are points on macOS; on Windows pixels as the process sees them, which
// depends on its DPI awareness (physical pixels when per-monitor aware); on
// Linux whatever the StatusNotifierItem host sends, often 0, 0 on Wayland.
type Point struct{ X, Y float64 }

// Rect is a screen rectangle in the same space as Point.
type Rect struct{ X, Y, Width, Height float64 }

// ClickEvent describes a click on the tray icon.
type ClickEvent struct {
	Button MouseButton
	// Position is where the pointer was.
	Position Point
	// Bounds is the icon's rectangle at the time of the click, the anchor for
	// a popover or window shown next to the icon. Zero if the platform could
	// not tell.
	Bounds Rect
}

// Tray is one icon in the system tray.
type Tray struct {
	mu     sync.Mutex
	cfg    Config
	closed bool
	events *eventq.Queue
	p      *platformTray
}

// New creates a tray icon and shows it.
func New(cfg Config) (*Tray, error) {
	t := &Tray{cfg: cfg, events: eventq.New()}
	p, err := newPlatformTray(t)
	if err != nil {
		t.events.Close()
		return nil, err
	}
	t.p = p
	return t, nil
}

// Run runs the platform's event loop on the calling goroutine and calls fn on
// another goroutine; it returns what fn returns, once fn has returned. fn gets
// a context derived from ctx and should return when it ends. Trays need the
// loop until they are closed, so close them before fn returns.
//
// Run is only needed by programs that have no other UI; under a toolkit that
// runs its own loop, use New alone.
//
// On macOS Run must be called from the main goroutine, locked to the main
// thread (see ErrNotMainThread); it also hides the Dock icon. The loop is
// github.com/timzifer/go-macapp's mainthread.Run, so other libraries in the
// process share it instead of starting their own; if one of them already
// drives the loop, Run fails with go-macapp's ErrLoopOwned, and New alone is
// enough. When macOS asks the application to quit (logout, shutdown), ctx
// ends and the process exits once fn has returned, without Run returning.
// On the other platforms Run just calls fn.
func Run(ctx context.Context, fn func(ctx context.Context) error) error {
	return runLoop(ctx, fn)
}

func (t *Tray) update(apply func(c *Config), push func(p *platformTray, c Config)) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return ErrClosed
	}
	apply(&t.cfg)
	push(t.p, t.cfg)
	return nil
}

// SetIcon replaces the icon.
func (t *Tray) SetIcon(icon Icon) error {
	return t.update(func(c *Config) { c.Icon = icon }, (*platformTray).setIcon)
}

// SetTitle replaces the text shown next to the icon (macOS; Windows shows
// none).
func (t *Tray) SetTitle(title string) error {
	return t.update(func(c *Config) { c.Title = title }, (*platformTray).setTitle)
}

// SetTooltip replaces the tooltip.
func (t *Tray) SetTooltip(tooltip string) error {
	return t.update(func(c *Config) { c.Tooltip = tooltip }, (*platformTray).setTooltip)
}

// SetMenu replaces the whole menu. It may be called while the menu is open,
// from OnMenuOpen or a timer: on macOS a menu with the same structure (the
// same entries, separators and submenus, only labels, icons, check marks or
// enabled flags changed) shows the change at once, and its clicks run the new
// handlers. Otherwise, and on Windows always, the open menu stays as it is
// and keeps working, and the new one takes its place once it has closed; when
// SetMenu is called several times meanwhile, the last call wins. On Linux the
// host draws the menu and decides when it shows the new one; until then a
// click on an entry of the old one does nothing.
func (t *Tray) SetMenu(items []MenuItem) error {
	items = cloneItems(items)
	return t.update(func(c *Config) { c.Menu = items }, (*platformTray).setMenu)
}

// Show makes the icon visible again after Hide.
func (t *Tray) Show() error {
	return t.update(func(*Config) {}, func(p *platformTray, _ Config) { p.setVisible(true) })
}

// Hide removes the icon from the tray without closing it.
func (t *Tray) Hide() error {
	return t.update(func(*Config) {}, func(p *platformTray, _ Config) { p.setVisible(false) })
}

// Bounds returns the icon's rectangle on screen.
func (t *Tray) Bounds() (Rect, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return Rect{}, ErrClosed
	}
	return t.p.bounds()
}

// Close removes the icon and stops its callbacks. Callbacks already queued
// still run. Close is idempotent.
func (t *Tray) Close() error {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return nil
	}
	t.closed = true
	t.p.close()
	t.mu.Unlock()
	t.events.Close()
	return nil
}
