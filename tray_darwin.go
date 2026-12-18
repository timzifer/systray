//go:build darwin

package systray

import (
	"fmt"
	"sync"
	"time"

	"github.com/ebitengine/purego/objc"

	"github.com/timzifer/systray/internal/cocoa"
)

// AppKit constants.
const (
	nsVariableStatusItemLength = -1.0

	nsEventTypeLeftMouseUp     = 2
	nsEventTypeRightMouseUp    = 4
	nsEventTypeAppDefined      = 15
	nsEventMaskLeftMouseUp     = 1 << nsEventTypeLeftMouseUp
	nsEventMaskRightMouseUp    = 1 << nsEventTypeRightMouseUp
	nsEventModifierFlagControl = 1 << 18

	nsNoImage    = 0
	nsImageOnly  = 1
	nsImageLeft  = 2
	nsControlOn  = 1
	nsControlOff = 0

	statusIconHeight = 18.0 // points; the menu bar is 22-24pt tall
	menuIconHeight   = 16.0

	// newTimeout bounds how long New waits for the main run loop.
	newTimeout = 5 * time.Second
)

// Selectors of the target class; they are ours, so they are not in
// internal/cocoa/symbols.txt.
var (
	targetOnce  sync.Once
	targetErr   error
	targetClass objc.Class
	selButton   objc.SEL // buttonClicked:
	selItem     objc.SEL // itemClicked:
	selMenuOpen objc.SEL // menuWillOpen:

	// targets maps a target instance to its tray. Main thread only.
	targets = map[objc.ID]*platformTray{}
)

// platformTray holds the AppKit side of a Tray. Every field is read and
// written on the main thread only, which is why the click handlers never
// need the Tray's mutex: a goroutine holding it may be waiting in cocoa.Do
// for the very thread a handler runs on.
type platformTray struct {
	t *Tray

	item   objc.ID // NSStatusItem, retained
	button objc.ID // NSStatusBarButton, owned by item
	target objc.ID // TSYTrayTarget, retained
	menu   objc.ID // root NSMenu, retained; 0 without items

	handlers map[int]func()
	nextTag  int

	onClick, onSecondary func(ClickEvent)
	onMenuOpen           func()
	hasTitle, hasImage   bool
}

func registerTarget() error {
	selButton = objc.RegisterName("buttonClicked:")
	selItem = objc.RegisterName("itemClicked:")
	selMenuOpen = objc.RegisterName("menuWillOpen:")

	const name = "TSYTrayTarget"
	if c := objc.GetClass(name); c != 0 {
		// Another copy of this package in the same binary registered it with
		// its own Go functions; ours would never be called.
		return fmt.Errorf("systray: Objective-C class %s already registered", name)
	}
	var protocols []*objc.Protocol
	if p := objc.GetProtocol("NSMenuDelegate"); p != nil {
		protocols = append(protocols, p)
	}
	var err error
	targetClass, err = objc.RegisterClass(name, cocoa.ClsNSObject, protocols, nil, []objc.MethodDef{
		{Cmd: selButton, Fn: func(self objc.ID, _ objc.SEL, _ objc.ID) {
			if p := targets[self]; p != nil {
				p.buttonClicked()
			}
		}},
		{Cmd: selItem, Fn: func(self objc.ID, _ objc.SEL, sender objc.ID) {
			if p := targets[self]; p != nil {
				p.itemClicked(objc.Send[int](sender, cocoa.SelTag))
			}
		}},
		{Cmd: selMenuOpen, Fn: func(self objc.ID, _ objc.SEL, _ objc.ID) {
			if p := targets[self]; p != nil && p.onMenuOpen != nil {
				p.t.emit(p.onMenuOpen)
			}
		}},
	})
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
		handlers:    map[int]func(){},
		onClick:     cfg.OnClick,
		onSecondary: cfg.OnSecondaryClick,
		onMenuOpen:  cfg.OnMenuOpen,
	}
	err := cocoa.DoTimeout(func() {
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
		p.applyMenu(cfg.Menu)
	}, newTimeout)
	if err == cocoa.ErrTimeout {
		return nil, ErrNoMainLoop
	}
	return p, err
}

func (p *platformTray) setIcon(c Config)    { cocoa.Do(func() { p.applyIcon(c.Icon) }) }
func (p *platformTray) setTitle(c Config)   { cocoa.Do(func() { p.applyTitle(c.Title) }) }
func (p *platformTray) setTooltip(c Config) { cocoa.Do(func() { p.applyTooltip(c.Tooltip) }) }
func (p *platformTray) setMenu(c Config)    { cocoa.Do(func() { p.applyMenu(c.Menu) }) }

func (p *platformTray) setVisible(v bool) {
	cocoa.Do(func() { p.item.Send(cocoa.SelSetVisible, v) })
}

func (p *platformTray) bounds() (r Rect, err error) {
	cocoa.Do(func() { r = p.iconBounds() })
	return r, nil
}

func (p *platformTray) close() {
	cocoa.Do(func() {
		// Detach everything while the item is alive: removeStatusItem: and
		// release may deallocate it (and its button) right away.
		p.button.Send(cocoa.SelSetTarget, objc.ID(0))
		p.releaseMenu()
		objc.ID(cocoa.ClsNSStatusBar).Send(cocoa.SelSystemStatusBar).Send(cocoa.SelRemoveStatusItem, p.item)
		p.item.Send(cocoa.SelRelease)
		delete(targets, p.target)
		p.target.Send(cocoa.SelRelease)
		p.item, p.button, p.target = 0, 0, 0
		p.handlers = nil
	})
}

// Everything below runs on the main thread.

func (p *platformTray) applyIcon(icon Icon) {
	img := newImage(icon, statusIconHeight)
	p.button.Send(cocoa.SelSetImage, img)
	if img != 0 {
		img.Send(cocoa.SelRelease)
	}
	p.hasImage = img != 0
	p.updateImagePosition()
}

func (p *platformTray) applyTitle(title string) {
	p.button.Send(cocoa.SelSetTitle, cocoa.String(title))
	p.hasTitle = title != ""
	p.updateImagePosition()
}

func (p *platformTray) applyTooltip(tip string) {
	var s objc.ID
	if tip != "" {
		s = cocoa.String(tip)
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

func (p *platformTray) applyMenu(items []MenuItem) {
	old := p.menu
	p.handlers = map[int]func(){}
	p.nextTag = 0
	p.menu = 0
	if len(items) > 0 {
		p.menu = p.buildMenu(items)
		p.menu.Send(cocoa.SelSetDelegate, p.target)
	}
	// Without a click handler the status item opens the menu by itself;
	// with one, the menu is attached only while it is shown (popUpMenu).
	if p.onClick == nil {
		p.item.Send(cocoa.SelSetMenu, p.menu)
	}
	if old != 0 {
		old.Send(cocoa.SelSetDelegate, objc.ID(0))
		old.Send(cocoa.SelRelease)
	}
}

func (p *platformTray) releaseMenu() {
	if p.menu != 0 {
		p.item.Send(cocoa.SelSetMenu, objc.ID(0))
		p.menu.Send(cocoa.SelSetDelegate, objc.ID(0))
		p.menu.Send(cocoa.SelRelease)
		p.menu = 0
	}
}

// buildMenu returns a retained NSMenu for items.
func (p *platformTray) buildMenu(items []MenuItem) objc.ID {
	menu := objc.ID(cocoa.ClsNSMenu).Send(cocoa.SelAlloc).Send(cocoa.SelInitWithTitle, cocoa.String(""))
	menu.Send(cocoa.SelSetAutoenablesItems, false)
	for _, it := range items {
		if it.IsSeparator() {
			menu.Send(cocoa.SelAddItem, objc.ID(cocoa.ClsNSMenuItem).Send(cocoa.SelSeparatorItem))
			continue
		}
		action := selItem
		if len(it.Submenu) > 0 {
			action = 0
		}
		mi := objc.ID(cocoa.ClsNSMenuItem).Send(cocoa.SelAlloc).Send(cocoa.SelInitWithTitleActionKeyEquivalent,
			cocoa.String(it.Label), action, cocoa.String(""))
		if action != 0 {
			p.nextTag++
			p.handlers[p.nextTag] = it.OnClick
			mi.Send(cocoa.SelSetTarget, p.target)
			mi.Send(cocoa.SelSetTag, p.nextTag)
		}
		mi.Send(cocoa.SelSetEnabled, !it.Disabled)
		state := nsControlOff
		if it.Checked {
			state = nsControlOn
		}
		mi.Send(cocoa.SelSetState, state)
		if it.Tooltip != "" {
			mi.Send(cocoa.SelSetToolTip, cocoa.String(it.Tooltip))
		}
		if img := newImage(it.Icon, menuIconHeight); img != 0 {
			mi.Send(cocoa.SelSetImage, img)
			img.Send(cocoa.SelRelease)
		}
		if len(it.Submenu) > 0 {
			sub := p.buildMenu(it.Submenu)
			mi.Send(cocoa.SelSetSubmenu, sub)
			sub.Send(cocoa.SelRelease)
		}
		menu.Send(cocoa.SelAddItem, mi)
		mi.Send(cocoa.SelRelease)
	}
	return menu
}

func (p *platformTray) buttonClicked() {
	app := objc.ID(cocoa.ClsNSApplication).Send(cocoa.SelSharedApplication)
	ev := app.Send(cocoa.SelCurrentEvent)
	secondary := false
	if ev != 0 {
		typ := objc.Send[uint](ev, cocoa.SelType)
		mods := objc.Send[uint](ev, cocoa.SelModifierFlags)
		secondary = typ == nsEventTypeRightMouseUp || mods&nsEventModifierFlagControl != 0
	}
	click := ClickEvent{Button: ButtonPrimary, Position: p.mouseLocation(), Bounds: p.iconBounds()}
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
	if p.menu == 0 || p.onClick == nil {
		return
	}
	p.item.Send(cocoa.SelSetMenu, p.menu)
	p.button.Send(cocoa.SelPerformClick, objc.ID(0))
	p.item.Send(cocoa.SelSetMenu, objc.ID(0))
}

func (p *platformTray) itemClicked(tag int) {
	if h := p.handlers[tag]; h != nil {
		p.t.emit(h)
	}
}

func (p *platformTray) iconBounds() Rect {
	win := p.button.Send(cocoa.SelWindow)
	if win == 0 {
		return Rect{}
	}
	f := objc.Send[cocoa.Rect](win, cocoa.SelFrame)
	h := cocoa.PrimaryScreenHeight()
	return Rect{
		X:      f.Origin.X,
		Y:      h - (f.Origin.Y + f.Size.Height),
		Width:  f.Size.Width,
		Height: f.Size.Height,
	}
}

func (p *platformTray) mouseLocation() Point {
	pt := objc.Send[cocoa.Point](objc.ID(cocoa.ClsNSEvent), cocoa.SelMouseLocation)
	return Point{X: pt.X, Y: cocoa.PrimaryScreenHeight() - pt.Y}
}

// newImage returns a retained NSImage scaled to height points, or 0.
func newImage(icon Icon, height float64) objc.ID {
	if icon.IsZero() {
		return 0
	}
	img := objc.ID(cocoa.ClsNSImage).Send(cocoa.SelAlloc).Send(cocoa.SelInitWithData, cocoa.Data(icon.png))
	if img == 0 {
		return 0
	}
	sz := objc.Send[cocoa.Size](img, cocoa.SelSize)
	w := height
	if sz.Height > 0 {
		w = sz.Width * height / sz.Height
	}
	img.Send(cocoa.SelSetSize, cocoa.Size{Width: w, Height: height})
	img.Send(cocoa.SelSetTemplate, icon.template)
	return img
}

// emit queues a callback on the tray's event goroutine.
// It moves to systray.go once a second backend uses it.
func (t *Tray) emit(fn func()) {
	if fn != nil {
		t.events.Push(fn)
	}
}
