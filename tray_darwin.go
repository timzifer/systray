//go:build darwin

package systray

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/ebitengine/purego/objc"

	"github.com/timzifer/go-macapp/app"
	"github.com/timzifer/go-macapp/image"
	"github.com/timzifer/go-macapp/mainthread"
	"github.com/timzifer/go-macapp/menu"
	akobjc "github.com/timzifer/go-objc"

	"github.com/timzifer/systray/internal/cocoa"
)

// AppKit constants.
const (
	nsVariableStatusItemLength = -1.0

	nsEventTypeLeftMouseUp     = 2
	nsEventTypeRightMouseUp    = 4
	nsEventMaskLeftMouseUp     = 1 << nsEventTypeLeftMouseUp
	nsEventMaskRightMouseUp    = 1 << nsEventTypeRightMouseUp
	nsEventModifierFlagControl = 1 << 18

	nsNoImage   = 0
	nsImageOnly = 1
	nsImageLeft = 2

	statusIconHeight = 18.0 // points; the menu bar is 22-24pt tall

	// newTimeout bounds how long New waits for the main run loop.
	newTimeout = 5 * time.Second
)

var (
	targetOnce  sync.Once
	targetErr   error
	targetClass objc.Class
	selButton   objc.SEL // buttonClicked:, ours, so not in symbols.txt

	// targets maps a target instance to its tray. Main thread only.
	targets = map[objc.ID]*platformTray{}
)

// platformTray holds the AppKit side of a Tray. Every field is read and
// written on the main thread only, which is why the click handlers never
// need the Tray's mutex: a goroutine holding it may be waiting in
// mainthread.Do for the very thread a handler runs on.
type platformTray struct {
	t *Tray

	item   objc.ID    // NSStatusItem, retained
	button objc.ID    // NSStatusBarButton, owned by item
	target objc.ID    // TSYTrayTarget, retained
	menu   *menu.Menu // nil without items

	onClick, onSecondary    func(ClickEvent)
	onMenuOpen, onMenuClose func()
	hasTitle, hasImage      bool
}

func registerTarget() error {
	selButton = objc.RegisterName("buttonClicked:")
	var err error
	targetClass, err = akobjc.RegisterClass(akobjc.ClassDef{
		Name:  "TSYTrayTarget",
		Super: cocoa.ClsNSObject,
		Methods: []objc.MethodDef{
			{Cmd: selButton, Fn: func(self objc.ID, _ objc.SEL, _ objc.ID) {
				if p := targets[self]; p != nil {
					p.buttonClicked()
				}
			}},
		},
	})
	if errors.Is(err, akobjc.ErrClassExists) {
		// Another copy of this package in the same binary registered it with
		// its own Go functions; ours would never be called.
		return fmt.Errorf("systray: %w", err)
	}
	return err
}

func newPlatformTray(t *Tray) (*platformTray, error) {
	if err := cocoa.Bind(); err != nil {
		return nil, err
	}
	targetOnce.Do(func() { targetErr = registerTarget() })
	if targetErr != nil {
		return nil, targetErr
	}
	cfg := t.cfg // not shared yet
	p := &platformTray{
		t:           t,
		onClick:     cfg.OnClick,
		onSecondary: cfg.OnSecondaryClick,
		onMenuOpen:  cfg.OnMenuOpen,
		onMenuClose: cfg.OnMenuClose,
	}
	var menuErr error
	err := mainthread.DoTimeout(func() {
		bar := objc.ID(cocoa.ClsNSStatusBar).Send(cocoa.SelSystemStatusBar)
		p.item = bar.Send(cocoa.SelStatusItemWithLength, nsVariableStatusItemLength).Send(cocoa.SelRetain)
		p.button = p.item.Send(cocoa.SelButton)
		p.target = objc.ID(targetClass).Send(cocoa.SelAlloc).Send(cocoa.SelInit)
		targets[p.target] = p

		p.button.Send(cocoa.SelSetTarget, p.target)
		p.button.Send(cocoa.SelSetAction, selButton)
		p.button.Send(cocoa.SelSendActionOn, uint64(nsEventMaskLeftMouseUp|nsEventMaskRightMouseUp))

		p.applyIcon(cfg.Icon)
		p.applyTitle(cfg.Title)
		p.applyTooltip(cfg.Tooltip)
		if menuErr = p.applyMenu(cfg.Menu); menuErr == nil && p.menu == nil {
			// Build an empty menu once so that a failure to register its
			// class shows up here and not in SetMenu, which cannot fail.
			var m *menu.Menu
			m, menuErr = menu.New(nil, menu.Options{Dispatch: p.t.emit})
			m.Release()
		}
	}, newTimeout)
	if errors.Is(err, mainthread.ErrTimeout) {
		return nil, ErrNoMainLoop
	}
	if err != nil {
		return nil, err
	}
	if menuErr != nil {
		p.close()
		return nil, menuErr
	}
	return p, nil
}

func (p *platformTray) setIcon(c Config)    { mainthread.Do(func() { p.applyIcon(c.Icon) }) }
func (p *platformTray) setTitle(c Config)   { mainthread.Do(func() { p.applyTitle(c.Title) }) }
func (p *platformTray) setTooltip(c Config) { mainthread.Do(func() { p.applyTooltip(c.Tooltip) }) }

func (p *platformTray) setMenu(c Config) {
	mainthread.Do(func() {
		if err := p.applyMenu(c.Menu); err != nil {
			// menu.New only fails when its class cannot be registered,
			// and newPlatformTray has built a menu successfully before.
			panic(err)
		}
	})
}

func (p *platformTray) setVisible(v bool) {
	mainthread.Do(func() { p.item.Send(cocoa.SelSetVisible, v) })
}

func (p *platformTray) bounds() (r Rect, err error) {
	mainthread.Do(func() { r = p.iconBounds() })
	return r, nil
}

func (p *platformTray) close() {
	mainthread.Do(func() {
		// Detach everything while the item is alive: removeStatusItem: and
		// release may deallocate it (and its button) right away.
		p.button.Send(cocoa.SelSetTarget, objc.ID(0))
		p.releaseMenu()
		objc.ID(cocoa.ClsNSStatusBar).Send(cocoa.SelSystemStatusBar).Send(cocoa.SelRemoveStatusItem, p.item)
		p.item.Send(cocoa.SelRelease)
		delete(targets, p.target)
		p.target.Send(cocoa.SelRelease)
		p.item, p.button, p.target = 0, 0, 0
	})
}

// Everything below runs on the main thread.

func (p *platformTray) applyIcon(icon Icon) {
	var img objc.ID
	if icon.layers != nil {
		img = layeredNSImage(icon.layers, statusIconHeight)
	}
	if img == 0 {
		// A layered icon CoreGraphics refused falls back to its composed PNG.
		img = nsImage(icon).NSImage(statusIconHeight)
	}
	p.button.Send(cocoa.SelSetImage, img)
	if img != 0 {
		img.Send(cocoa.SelRelease)
	}
	p.hasImage = img != 0
	p.updateImagePosition()
}

func (p *platformTray) applyTitle(title string) {
	p.button.Send(cocoa.SelSetTitle, akobjc.NSString(title))
	p.hasTitle = title != ""
	p.updateImagePosition()
}

func (p *platformTray) applyTooltip(tip string) {
	var s objc.ID
	if tip != "" {
		s = akobjc.NSString(tip)
	}
	p.button.Send(cocoa.SelSetToolTip, s)
}

func (p *platformTray) updateImagePosition() {
	pos := nsNoImage
	switch {
	case p.hasImage && p.hasTitle:
		pos = nsImageLeft
	case p.hasImage:
		pos = nsImageOnly
	}
	p.button.Send(cocoa.SelSetImagePosition, uint(pos))
}

// applyMenu keeps one menu.Menu for the tray and changes it with Update,
// which copes with a menu that is on screen: a change of labels, check
// marks or enabled flags shows at once, a change of structure waits until
// the menu has closed, and the open menu keeps working meanwhile (issue #8).
func (p *platformTray) applyMenu(items []MenuItem) error {
	if len(items) == 0 {
		// Release waits for an open menu to close.
		p.releaseMenu()
		return nil
	}
	if p.menu != nil {
		p.menu.Update(menuItems(items))
		return nil
	}
	m, err := menu.New(menuItems(items), menu.Options{
		// The tray's queue keeps menu clicks in order with icon clicks.
		Dispatch:   p.t.emit,
		OnWillOpen: p.onMenuOpen,
		OnDidClose: p.onMenuClose,
	})
	if err != nil {
		return err
	}
	p.menu = m
	// Without a click handler the status item opens the menu by itself;
	// with one, the menu is attached only while it is shown (popUpMenu).
	if p.onClick == nil {
		p.item.Send(cocoa.SelSetMenu, p.menuID())
	}
	return nil
}

func (p *platformTray) releaseMenu() {
	if p.menu != nil {
		p.item.Send(cocoa.SelSetMenu, objc.ID(0))
		p.menu.Release()
		p.menu = nil
	}
}

func (p *platformTray) menuID() objc.ID {
	if p.menu == nil {
		return 0
	}
	return p.menu.ID()
}

func (p *platformTray) buttonClicked() {
	secondary := false
	if nsApp := app.Current(); nsApp != 0 {
		if ev := nsApp.Send(cocoa.SelCurrentEvent); ev != 0 {
			typ := objc.Send[uint](ev, cocoa.SelType)
			mods := objc.Send[uint](ev, cocoa.SelModifierFlags)
			secondary = typ == nsEventTypeRightMouseUp || mods&nsEventModifierFlagControl != 0
		}
	}
	mouse := cocoa.MouseLocation()
	click := ClickEvent{Button: ButtonPrimary, Position: Point{X: mouse.X, Y: mouse.Y}, Bounds: p.iconBounds()}
	handler := p.onClick
	if secondary {
		click.Button = ButtonSecondary
		handler = p.onSecondary
	}
	if handler != nil {
		p.t.emit(func() { handler(click) })
		return
	}
	p.popUpMenu()
}

// popUpMenu shows the menu under the icon while a click handler keeps it
// detached from the status item. performClick: tracks the menu and returns
// once it is closed.
func (p *platformTray) popUpMenu() {
	if p.menu == nil || p.onClick == nil {
		return
	}
	p.item.Send(cocoa.SelSetMenu, p.menu.ID())
	p.button.Send(cocoa.SelPerformClick, objc.ID(0))
	p.item.Send(cocoa.SelSetMenu, objc.ID(0))
}

func (p *platformTray) iconBounds() Rect {
	win := p.button.Send(cocoa.SelWindow)
	if win == 0 {
		return Rect{}
	}
	r := cocoa.FromAppKit(objc.Send[cocoa.Rect](win, cocoa.SelFrame))
	return Rect{X: r.Origin.X, Y: r.Origin.Y, Width: r.Size.Width, Height: r.Size.Height}
}

// nsImage converts an Icon; the zero Icon gives the zero image.
func nsImage(icon Icon) image.Image {
	img := image.PNG(icon.png)
	if icon.template {
		img = img.Template()
	}
	return img
}

// menuItems converts the platform-neutral menu tree into go-macapp's.
func menuItems(items []MenuItem) []menu.Item {
	out := make([]menu.Item, 0, len(items))
	for _, it := range items {
		if it.IsSeparator() {
			out = append(out, menu.Separator())
			continue
		}
		out = append(out, menu.Item{
			Label:    it.Label,
			Tooltip:  it.Tooltip,
			Icon:     nsImage(it.Icon),
			Disabled: it.Disabled,
			Checked:  it.Checked,
			Submenu:  menuItems(it.Submenu),
			OnClick:  it.OnClick,
		})
	}
	return out
}
