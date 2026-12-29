//go:build linux || freebsd || openbsd || netbsd

package systray

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/timzifer/systray/internal/dbusmenu"
	"github.com/timzifer/systray/internal/dbustest"
)

const wait = 2 * time.Second

// host plays the panel: it owns the watcher name and records registrations.
type host struct {
	conn       *dbus.Conn
	registered chan string
	signals    chan *dbus.Signal
}

type watcher struct{ h *host }

func (w watcher) RegisterStatusNotifierItem(service string) *dbus.Error {
	w.h.registered <- service
	return nil
}

func newHost(t *testing.T, bus *dbustest.Bus) *host {
	t.Helper()
	h := &host{conn: bus.Conn(t), registered: make(chan string, 4), signals: make(chan *dbus.Signal, 64)}
	h.conn.Signal(h.signals)
	if err := h.conn.Export(watcher{h}, watcherPath, watcherInterface); err != nil {
		t.Fatal(err)
	}
	h.claim(t)
	return h
}

func (h *host) claim(t *testing.T) {
	t.Helper()
	reply, err := h.conn.RequestName(watcherName, dbus.NameFlagDoNotQueue)
	if err != nil || reply != dbus.RequestNameReplyPrimaryOwner {
		t.Fatalf("RequestName(%s) = %v, %v", watcherName, reply, err)
	}
}

func (h *host) waitRegistered(t *testing.T) string {
	t.Helper()
	select {
	case name := <-h.registered:
		return name
	case <-time.After(wait):
		t.Fatal("item did not register with the watcher")
		return ""
	}
}

// waitSignal waits for a signal with the given full name and returns it.
func (h *host) waitSignal(t *testing.T, name string) *dbus.Signal {
	t.Helper()
	deadline := time.After(wait)
	for {
		select {
		case sig := <-h.signals:
			if sig.Name == name {
				return sig
			}
		case <-deadline:
			t.Fatalf("no %s signal", name)
			return nil
		}
	}
}

func (h *host) item(name string) dbus.BusObject { return h.conn.Object(name, sniPath) }

func (h *host) prop(t *testing.T, name, prop string) any {
	t.Helper()
	v, err := h.item(name).GetProperty(sniInterface + "." + prop)
	if err != nil {
		t.Fatalf("Get %s: %v", prop, err)
	}
	return v.Value()
}

func useBus(t *testing.T, bus *dbustest.Bus) {
	old := sessionBus
	sessionBus = bus.Dial
	t.Cleanup(func() { sessionBus = old })
}

func testIcon(t *testing.T) Icon {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 8, 4))
	for i := range img.Pix {
		img.Pix[i] = 0xff
	}
	img.SetNRGBA(0, 0, color.NRGBA{R: 1, G: 2, B: 3, A: 255})
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return IconPNG(b.Bytes())
}

func recv[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(wait):
		t.Fatalf("no %s", what)
		var zero T
		return zero
	}
}

func TestSNIItem(t *testing.T) {
	bus := dbustest.New(t)
	useBus(t, bus)
	h := newHost(t, bus)

	clicks := make(chan ClickEvent, 4)
	items := make(chan string, 4)
	opened := make(chan struct{}, 4)
	closed := make(chan struct{}, 4)
	tray, err := New(Config{
		Icon:    testIcon(t),
		Tooltip: "hello",
		Menu: []MenuItem{
			{Label: "Open_file", OnClick: func() { items <- "open" }},
			Separator(),
			{Label: "More", Submenu: []MenuItem{{Label: "Deep", Checked: true, OnClick: func() { items <- "deep" }}}},
			{Label: "Off", Disabled: true},
		},
		OnClick:     func(ev ClickEvent) { clicks <- ev },
		OnMenuOpen:  func() { opened <- struct{}{} },
		OnMenuClose: func() { closed <- struct{}{} },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tray.Close() }()
	name := h.waitRegistered(t)
	if !strings.HasPrefix(name, "org.kde.StatusNotifierItem-") {
		t.Fatalf("registered %q", name)
	}

	t.Run("properties", func(t *testing.T) {
		if got := h.prop(t, name, "ItemIsMenu"); got != false {
			t.Errorf("ItemIsMenu = %v with OnClick set", got)
		}
		if got := h.prop(t, name, "Menu"); got != menuPath {
			t.Errorf("Menu = %v", got)
		}
		if got := h.prop(t, name, "Status"); got != "Active" {
			t.Errorf("Status = %v", got)
		}
		var icons []pixmap
		v, err := h.item(name).GetProperty(sniInterface + ".IconPixmap")
		if err != nil {
			t.Fatal(err)
		}
		if err := v.Store(&icons); err != nil {
			t.Fatal(err)
		}
		if len(icons) != len(iconSizes) {
			t.Fatalf("%d pixmaps, want %d", len(icons), len(iconSizes))
		}
		for i, pm := range icons {
			s := int32(iconSizes[i])
			if pm.Width != s || pm.Height != s || len(pm.Data) != int(s*s*4) {
				t.Errorf("pixmap %d: %dx%d, %d bytes", i, pm.Width, pm.Height, len(pm.Data))
			}
		}
		var tip toolTip
		v, err = h.item(name).GetProperty(sniInterface + ".ToolTip")
		if err != nil {
			t.Fatal(err)
		}
		if err := v.Store(&tip); err != nil {
			t.Fatal(err)
		}
		if tip.Title != "hello" {
			t.Errorf("ToolTip title = %q", tip.Title)
		}
	})

	t.Run("activate", func(t *testing.T) {
		if err := h.item(name).Call(sniInterface+".Activate", 0, int32(10), int32(20)).Err; err != nil {
			t.Fatal(err)
		}
		ev := recv(t, clicks, "click")
		if ev.Button != ButtonPrimary || ev.Position != (Point{X: 10, Y: 20}) {
			t.Errorf("click = %+v", ev)
		}
	})

	menu := h.conn.Object(name, menuPath)
	var layout dbusmenu.Layout
	var rev uint32
	getLayout := func(t *testing.T) {
		t.Helper()
		if err := menu.Call(dbusmenu.Interface+".GetLayout", 0, int32(0), int32(-1), []string{}).Store(&rev, &layout); err != nil {
			t.Fatal(err)
		}
	}
	child := func(t *testing.T, l dbusmenu.Layout, i int) dbusmenu.Layout {
		t.Helper()
		var c dbusmenu.Layout
		if err := dbus.Store([]any{l.Children[i].Value()}, &c); err != nil {
			t.Fatal(err)
		}
		return c
	}

	t.Run("layout", func(t *testing.T) {
		getLayout(t)
		if len(layout.Children) != 4 {
			t.Fatalf("%d root children, want 4", len(layout.Children))
		}
		first := child(t, layout, 0)
		if got := first.Props["label"].Value(); got != "Open__file" {
			t.Errorf("label = %v, want the underscore escaped", got)
		}
		if got := child(t, layout, 1).Props["type"].Value(); got != "separator" {
			t.Errorf("type = %v", got)
		}
		if got := child(t, layout, 3).Props["enabled"].Value(); got != false {
			t.Errorf("enabled = %v", got)
		}
		more := child(t, layout, 2)
		if len(more.Children) != 1 {
			t.Fatalf("submenu has %d children", len(more.Children))
		}
		deep := child(t, more, 0)
		if deep.Props["toggle-state"].Value() != int32(1) {
			t.Errorf("Deep props = %v", deep.Props)
		}

		for _, c := range []struct {
			id   int32
			want string
		}{{first.ID, "open"}, {deep.ID, "deep"}} {
			if err := menu.Call(dbusmenu.Interface+".Event", 0, c.id, "clicked", dbus.MakeVariant(""), uint32(0)).Err; err != nil {
				t.Fatal(err)
			}
			if got := recv(t, items, "item click"); got != c.want {
				t.Errorf("clicked %q, want %q", got, c.want)
			}
		}
	})

	t.Run("menu open", func(t *testing.T) {
		if err := menu.Call(dbusmenu.Interface+".AboutToShow", 0, int32(0)).Err; err != nil {
			t.Fatal(err)
		}
		// Hosts often send both; only one OnMenuOpen.
		if err := menu.Call(dbusmenu.Interface+".Event", 0, int32(0), "opened", dbus.MakeVariant(""), uint32(0)).Err; err != nil {
			t.Fatal(err)
		}
		recv(t, opened, "OnMenuOpen")
		select {
		case <-opened:
			t.Error("OnMenuOpen ran twice for one opening")
		case <-time.After(100 * time.Millisecond):
		}
	})

	t.Run("OnMenuClose", func(t *testing.T) {
		// A submenu that closes is not the menu.
		for _, id := range []int32{layout.ID + 1, 0} {
			if err := menu.Call(dbusmenu.Interface+".Event", 0, id, "closed", dbus.MakeVariant(""), uint32(0)).Err; err != nil {
				t.Fatal(err)
			}
		}
		recv(t, closed, "OnMenuClose")
		select {
		case <-closed:
			t.Error("OnMenuClose ran for a submenu")
		case <-time.After(100 * time.Millisecond):
		}
	})

	t.Run("updates", func(t *testing.T) {
		old := rev
		if err := tray.SetMenu([]MenuItem{{Label: "Only"}}); err != nil {
			t.Fatal(err)
		}
		h.waitSignal(t, dbusmenu.Interface+".LayoutUpdated")
		getLayout(t)
		if rev <= old || len(layout.Children) != 1 {
			t.Errorf("after SetMenu: revision %d (was %d), %d children", rev, old, len(layout.Children))
		}

		if err := tray.Hide(); err != nil {
			t.Fatal(err)
		}
		sig := h.waitSignal(t, sniInterface+".NewStatus")
		if len(sig.Body) != 1 || sig.Body[0] != "Passive" {
			t.Errorf("NewStatus %v", sig.Body)
		}
		if err := tray.SetTooltip("bye"); err != nil {
			t.Fatal(err)
		}
		h.waitSignal(t, sniInterface+".NewToolTip")
		if err := tray.SetIcon(Icon{}); err != nil {
			t.Fatal(err)
		}
		h.waitSignal(t, sniInterface+".NewIcon")
	})

	t.Run("watcher restart", func(t *testing.T) {
		if _, err := h.conn.ReleaseName(watcherName); err != nil {
			t.Fatal(err)
		}
		h.claim(t)
		if got := h.waitRegistered(t); got != name {
			t.Errorf("re-registered %q, want %q", got, name)
		}
	})

	t.Run("close", func(t *testing.T) {
		if err := tray.Close(); err != nil {
			t.Fatal(err)
		}
		deadline := time.After(wait)
		for {
			select {
			case sig := <-h.signals:
				if sig.Name == "org.freedesktop.DBus.NameOwnerChanged" && sig.Body[0] == name && sig.Body[2] == "" {
					return
				}
			case <-deadline:
				t.Fatal("item name not released on Close")
			}
		}
	})
}

func TestSNISecondaryClickReplacesMenu(t *testing.T) {
	bus := dbustest.New(t)
	useBus(t, bus)
	h := newHost(t, bus)

	clicks := make(chan ClickEvent, 1)
	tray, err := New(Config{
		Title:            "app",
		Menu:             []MenuItem{{Label: "x"}},
		OnSecondaryClick: func(ev ClickEvent) { clicks <- ev },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tray.Close() }()
	name := h.waitRegistered(t)
	if got := h.prop(t, name, "Menu"); got != noMenuPath {
		t.Errorf("Menu = %v, want %v so the host calls ContextMenu", got, noMenuPath)
	}
	if got := h.prop(t, name, "ItemIsMenu"); got != true {
		t.Errorf("ItemIsMenu = %v without OnClick", got)
	}
	if got := h.prop(t, name, "Title"); got != "app" {
		t.Errorf("Title = %v", got)
	}
	if err := h.item(name).Call(sniInterface+".ContextMenu", 0, int32(5), int32(6)).Err; err != nil {
		t.Fatal(err)
	}
	if ev := recv(t, clicks, "secondary click"); ev.Button != ButtonSecondary || ev.Position != (Point{X: 5, Y: 6}) {
		t.Errorf("click = %+v", ev)
	}
	if _, err := tray.Bounds(); err == nil {
		t.Error("Bounds reported a rectangle SNI cannot know")
	}
}

func TestSNIWithoutWatcher(t *testing.T) {
	bus := dbustest.New(t)
	useBus(t, bus)
	tray, err := New(Config{Tooltip: "early"})
	if err != nil {
		t.Fatalf("New without a watcher: %v", err)
	}
	defer func() { _ = tray.Close() }()
	// The panel starts later: the item registers then.
	h := newHost(t, bus)
	if name := h.waitRegistered(t); !strings.HasPrefix(name, "org.kde.StatusNotifierItem-") {
		t.Errorf("registered %q", name)
	}
}
