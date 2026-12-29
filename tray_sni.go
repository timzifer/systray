//go:build linux || freebsd || openbsd || netbsd

package systray

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	_ "image/png" // Icons are PNG.
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/prop"

	"github.com/timzifer/systray/internal/dbusmenu"
	"github.com/timzifer/systray/internal/pixels"
)

// StatusNotifierItem names.
const (
	sniInterface     = "org.kde.StatusNotifierItem"
	sniPath          = dbus.ObjectPath("/StatusNotifierItem")
	menuPath         = dbus.ObjectPath("/MenuBar")
	noMenuPath       = dbus.ObjectPath("/NO_DBUSMENU")
	watcherName      = "org.kde.StatusNotifierWatcher"
	watcherPath      = dbus.ObjectPath("/StatusNotifierWatcher")
	watcherInterface = "org.kde.StatusNotifierWatcher"
)

// iconSizes are the pixmap sizes offered to the host, which picks the one
// closest to its panel.
var iconSizes = []int{16, 22, 24, 32, 48, 64}

var trayCount atomic.Int32

// sessionBus opens a private connection to the session bus. Tests replace
// it with a connection to a bus of their own.
var sessionBus = func() (*dbus.Conn, error) {
	conn, err := dbus.SessionBusPrivate()
	if err != nil {
		return nil, err
	}
	if err := conn.Auth(nil); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if err := conn.Hello(); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return conn, nil
}

// pixmap is one size of an icon: (iiay), ARGB32 in network byte order.
type pixmap struct {
	Width, Height int32
	Data          []byte
}

// toolTip is the ToolTip property: (sa(iiay)ss).
type toolTip struct {
	IconName    string
	Icon        []pixmap
	Title, Text string
}

// platformTray is one StatusNotifierItem on a private session bus
// connection of its own: closing the connection removes the item, and
// several trays never share an object path.
type platformTray struct {
	t     *Tray
	conn  *dbus.Conn
	name  string
	props *prop.Properties
	menu  *dbusmenu.Menu

	// Set by New, read-only afterwards; D-Bus goroutines read them.
	onClick, onSecondary func(ClickEvent)

	mu     sync.Mutex
	closed bool
}

func newPlatformTray(t *Tray) (*platformTray, error) {
	conn, err := sessionBus()
	if err != nil {
		return nil, fmt.Errorf("systray: connecting to the D-Bus session bus: %w", err)
	}
	cfg := t.cfg // not shared yet
	p := &platformTray{
		t:           t,
		conn:        conn,
		name:        fmt.Sprintf("org.kde.StatusNotifierItem-%d-%d", os.Getpid(), trayCount.Add(1)),
		onClick:     cfg.OnClick,
		onSecondary: cfg.OnSecondaryClick,
	}
	if err := p.export(cfg); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("systray: %w", err)
	}
	return p, nil
}

func (p *platformTray) export(cfg Config) error {
	reply, err := p.conn.RequestName(p.name, dbus.NameFlagDoNotQueue)
	if err != nil {
		return err
	}
	if reply != dbus.RequestNameReplyPrimaryOwner {
		return fmt.Errorf("bus name %s is taken", p.name)
	}
	p.menu, err = dbusmenu.Export(p.conn, menuPath, p.t.emit, cfg.OnMenuOpen, cfg.OnMenuClose)
	if err != nil {
		return err
	}
	p.menu.SetItems(menuItems(cfg.Menu))

	// Without a click handler the host opens the menu on any click
	// (ItemIsMenu). With a secondary-click handler there is no menu for the
	// host to show: it calls ContextMenu instead, as on the other platforms
	// the handler replaces the menu.
	menu := menuPath
	if cfg.OnSecondaryClick != nil {
		menu = noMenuPath
	}
	if err := p.conn.Export(sniServer{p}, sniPath, sniInterface); err != nil {
		return err
	}
	p.props, err = prop.Export(p.conn, sniPath, prop.Map{sniInterface: {
		"Category":            {Value: "ApplicationStatus"},
		"Id":                  {Value: appID()},
		"Title":               {Value: title(cfg.Title), Emit: prop.EmitTrue},
		"Status":              {Value: "Active", Emit: prop.EmitTrue},
		"WindowId":            {Value: int32(0)},
		"IconName":            {Value: ""},
		"IconPixmap":          {Value: iconPixmaps(cfg.Icon), Emit: prop.EmitTrue},
		"OverlayIconName":     {Value: ""},
		"OverlayIconPixmap":   {Value: []pixmap{}},
		"AttentionIconName":   {Value: ""},
		"AttentionIconPixmap": {Value: []pixmap{}},
		"AttentionMovieName":  {Value: ""},
		"ToolTip":             {Value: tooltip(cfg.Tooltip), Emit: prop.EmitTrue},
		"ItemIsMenu":          {Value: cfg.OnClick == nil},
		"Menu":                {Value: menu},
	}})
	if err != nil {
		return err
	}

	// Register now, and again whenever a watcher (re)appears: panels
	// restart, and at login the application may start before the panel.
	if err := p.conn.AddMatchSignal(
		dbus.WithMatchSender("org.freedesktop.DBus"),
		dbus.WithMatchInterface("org.freedesktop.DBus"),
		dbus.WithMatchMember("NameOwnerChanged"),
		dbus.WithMatchArg(0, watcherName),
	); err != nil {
		return err
	}
	signals := make(chan *dbus.Signal, 8)
	p.conn.Signal(signals)
	go p.watch(signals)
	p.register()
	return nil
}

// watch re-registers when a watcher appears. It ends when the connection is
// closed, which closes signals.
func (p *platformTray) watch(signals <-chan *dbus.Signal) {
	for sig := range signals {
		if sig.Name != "org.freedesktop.DBus.NameOwnerChanged" || len(sig.Body) != 3 {
			continue
		}
		name, _ := sig.Body[0].(string)
		if owner, _ := sig.Body[2].(string); name == watcherName && owner != "" {
			p.register()
		}
	}
}

// register announces the item to the watcher. Without one (GNOME without
// the AppIndicator extension, a panel that has not started yet) the item
// shows up once a watcher appears.
func (p *platformTray) register() {
	_ = p.conn.Object(watcherName, watcherPath).
		Call(watcherInterface+".RegisterStatusNotifierItem", 0, p.name).Err
}

func (p *platformTray) setIcon(c Config) {
	p.set("IconPixmap", iconPixmaps(c.Icon), "NewIcon")
}

func (p *platformTray) setTitle(c Config) {
	p.set("Title", title(c.Title), "NewTitle")
}

func (p *platformTray) setTooltip(c Config) {
	p.set("ToolTip", tooltip(c.Tooltip), "NewToolTip")
}

func (p *platformTray) setMenu(c Config) {
	p.menu.SetItems(menuItems(c.Menu))
}

func (p *platformTray) setVisible(v bool) {
	status := "Passive"
	if v {
		status = "Active"
	}
	p.set("Status", status, "NewStatus", status)
}

// set changes a property and sends the item's own change signal, which is
// what most hosts listen to (PropertiesChanged goes out as well).
func (p *platformTray) set(name string, value any, signal string, args ...any) {
	p.props.SetMust(sniInterface, name, value)
	_ = p.conn.Emit(sniPath, sniInterface+"."+signal, args...)
}

var errNoBounds = errors.New("systray: StatusNotifierItem hosts do not report where the icon is")

func (p *platformTray) bounds() (Rect, error) { return Rect{}, errNoBounds }

func (p *platformTray) close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return
	}
	p.closed = true
	// The watcher drops the item when its connection goes away.
	_ = p.conn.Close()
}

// click reports a click the host forwarded. x and y are screen coordinates
// as the host knows them; Wayland hosts often send 0, 0.
func (p *platformTray) click(button MouseButton, x, y int32) {
	handler := p.onClick
	if button == ButtonSecondary {
		handler = p.onSecondary
	}
	if handler == nil {
		return
	}
	ev := ClickEvent{Button: button, Position: Point{X: float64(x), Y: float64(y)}}
	p.t.emit(func() { handler(ev) })
}

// sniServer carries the org.kde.StatusNotifierItem methods.
type sniServer struct{ p *platformTray }

// Activate is the primary click.
func (s sniServer) Activate(x, y int32) *dbus.Error {
	s.p.click(ButtonPrimary, x, y)
	return nil
}

// SecondaryActivate is the middle click in the specification; there is no
// event for it yet.
func (s sniServer) SecondaryActivate(_, _ int32) *dbus.Error { return nil }

// ContextMenu is the secondary click; hosts only call it when the item has
// no dbusmenu.
func (s sniServer) ContextMenu(x, y int32) *dbus.Error {
	s.p.click(ButtonSecondary, x, y)
	return nil
}

// Scroll has no event yet.
func (s sniServer) Scroll(_ int32, _ string) *dbus.Error { return nil }

// ProvideXdgActivationToken is for items that raise a window on Wayland.
func (s sniServer) ProvideXdgActivationToken(_ string) *dbus.Error { return nil }

func appID() string {
	if exe, err := os.Executable(); err == nil {
		return filepath.Base(exe)
	}
	return "systray"
}

// title is the item's name for the host: the configured title, or the
// program's name. Hosts do not show it next to the icon.
func title(s string) string {
	if s != "" {
		return s
	}
	return appID()
}

func tooltip(s string) toolTip { return toolTip{Icon: []pixmap{}, Title: s} }

// iconPixmaps renders the icon at every size of iconSizes; none for the zero
// Icon or data that is not a PNG.
func iconPixmaps(icon Icon) []pixmap {
	out := []pixmap{}
	if icon.IsZero() {
		return out
	}
	img, _, err := image.Decode(bytes.NewReader(icon.png))
	if err != nil {
		return out
	}
	for _, size := range iconSizes {
		out = append(out, pixmap{
			Width:  int32(size),
			Height: int32(size),
			Data:   pixels.ARGB(pixels.Fit(img, size), size, size),
		})
	}
	return out
}

// menuItems converts the platform-neutral menu tree.
func menuItems(items []MenuItem) []dbusmenu.Item {
	out := make([]dbusmenu.Item, 0, len(items))
	for _, it := range items {
		out = append(out, dbusmenu.Item{
			Label:     it.Label,
			Icon:      it.Icon.png,
			Disabled:  it.Disabled,
			Checked:   it.Checked,
			Separator: it.IsSeparator(),
			Submenu:   menuItems(it.Submenu),
			OnClick:   it.OnClick,
		})
	}
	return out
}
