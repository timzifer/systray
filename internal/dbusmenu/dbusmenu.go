//go:build linux || freebsd || openbsd || netbsd

// Package dbusmenu serves a menu over D-Bus as com.canonical.dbusmenu, the
// protocol StatusNotifierItem hosts (KDE Plasma, the GNOME AppIndicator
// extension, waybar, ...) use to show an item's menu. The host draws the
// menu; this side only describes it and receives the clicks.
package dbusmenu

import (
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/prop"
)

// Interface is the D-Bus interface name.
const Interface = "com.canonical.dbusmenu"

// Item is one entry of a menu.
type Item struct {
	Label     string
	Icon      []byte // PNG; nil for none
	Disabled  bool
	Checked   bool
	Separator bool
	Submenu   []Item
	OnClick   func()
}

// openDebounce merges the several ways hosts announce that the menu opens
// (AboutToShow on the root, the "opened" event, both) into one OnOpen.
const openDebounce = 500 * time.Millisecond

// Menu is a menu exported on a connection.
type Menu struct {
	conn     *dbus.Conn
	path     dbus.ObjectPath
	dispatch func(func())
	onOpen   func()
	onClose  func()

	mu       sync.Mutex
	revision uint32
	nextID   int32
	nodes    map[int32]*node // every item of the current layout, root included
	lastOpen time.Time
}

type node struct {
	id       int32
	props    map[string]dbus.Variant
	children []*node
	onClick  func()
}

// Export serves an empty menu at path. Click, open and close callbacks are handed
// to dispatch, never run on a D-Bus goroutine.
func Export(conn *dbus.Conn, path dbus.ObjectPath, dispatch func(func()), onOpen, onClose func()) (*Menu, error) {
	m := &Menu{conn: conn, path: path, dispatch: dispatch, onOpen: onOpen, onClose: onClose, revision: 1}
	m.nodes = map[int32]*node{0: m.build(nil)}
	if err := conn.Export(server{m}, path, Interface); err != nil {
		return nil, err
	}
	_, err := prop.Export(conn, path, prop.Map{Interface: {
		"Version":       {Value: uint32(3)},
		"TextDirection": {Value: "ltr"},
		"Status":        {Value: "normal"},
		"IconThemePath": {Value: []string{}},
	}})
	if err != nil {
		return nil, err
	}
	return m, nil
}

// SetItems replaces the menu and tells the host its layout changed. Items
// get new ids, so a click on an entry of the old layout does nothing.
func (m *Menu) SetItems(items []Item) {
	m.mu.Lock()
	m.nodes = map[int32]*node{}
	m.nodes[0] = m.build(items)
	m.revision++
	rev := m.revision
	m.mu.Unlock()
	_ = m.conn.Emit(m.path, Interface+".LayoutUpdated", rev, int32(0))
}

// build returns the root node for items and fills m.nodes. Caller holds mu
// (or owns m exclusively).
func (m *Menu) build(items []Item) *node {
	root := &node{id: 0, props: map[string]dbus.Variant{"children-display": dbus.MakeVariant("submenu")}}
	root.children = m.buildChildren(items)
	return root
}

func (m *Menu) buildChildren(items []Item) []*node {
	out := make([]*node, 0, len(items))
	for _, it := range items {
		m.nextID++
		n := &node{id: m.nextID, props: props(it), onClick: it.OnClick}
		if !it.Separator && len(it.Submenu) > 0 {
			n.children = m.buildChildren(it.Submenu)
			n.onClick = nil
		}
		m.nodes[n.id] = n
		out = append(out, n)
	}
	return out
}

func props(it Item) map[string]dbus.Variant {
	if it.Separator {
		return map[string]dbus.Variant{"type": dbus.MakeVariant("separator")}
	}
	p := map[string]dbus.Variant{
		"label":   dbus.MakeVariant(Label(it.Label)),
		"enabled": dbus.MakeVariant(!it.Disabled),
		"visible": dbus.MakeVariant(true),
	}
	if it.Checked {
		p["toggle-type"] = dbus.MakeVariant("checkmark")
		p["toggle-state"] = dbus.MakeVariant(int32(1))
	}
	if len(it.Icon) > 0 {
		p["icon-data"] = dbus.MakeVariant(it.Icon)
	}
	if len(it.Submenu) > 0 {
		p["children-display"] = dbus.MakeVariant("submenu")
	}
	return p
}

// Label escapes a label for dbusmenu, where '_' marks the access key.
func Label(s string) string { return strings.ReplaceAll(s, "_", "__") }

func (m *Menu) clicked(id int32) {
	m.mu.Lock()
	n := m.nodes[id]
	m.mu.Unlock()
	if n != nil && n.onClick != nil {
		m.dispatch(n.onClick)
	}
}

func (m *Menu) opened() {
	if m.onOpen == nil {
		return
	}
	m.mu.Lock()
	now := time.Now()
	fire := now.Sub(m.lastOpen) > openDebounce
	m.lastOpen = now
	m.mu.Unlock()
	if fire {
		m.dispatch(m.onOpen)
	}
}

// Layout is one node of GetLayout's answer: (ia{sv}av).
type Layout struct {
	ID       int32
	Props    map[string]dbus.Variant
	Children []dbus.Variant
}

// ItemProps is one entry of GetGroupProperties' answer: (ia{sv}).
type ItemProps struct {
	ID    int32
	Props map[string]dbus.Variant
}

// Event is one entry of EventGroup: (isvu).
type Event struct {
	ID        int32
	EventID   string
	Data      dbus.Variant
	Timestamp uint32
}

func layout(n *node, depth int32, names []string) Layout {
	l := Layout{ID: n.id, Props: filter(n.props, names), Children: []dbus.Variant{}}
	if depth == 0 {
		return l
	}
	for _, c := range n.children {
		l.Children = append(l.Children, dbus.MakeVariant(layout(c, depth-1, names)))
	}
	return l
}

func filter(p map[string]dbus.Variant, names []string) map[string]dbus.Variant {
	if len(names) == 0 {
		return p
	}
	out := map[string]dbus.Variant{}
	for _, name := range names {
		if v, ok := p[name]; ok {
			out[name] = v
		}
	}
	return out
}

// server carries the D-Bus methods, so they stay off Menu's API.
type server struct{ m *Menu }

var errUnknownID = dbus.NewError("com.canonical.dbusmenu.Error.UnknownId", []any{"no such menu item"})

func (s server) GetLayout(parent, depth int32, names []string) (uint32, Layout, *dbus.Error) {
	s.m.mu.Lock()
	defer s.m.mu.Unlock()
	n := s.m.nodes[parent]
	if n == nil {
		return 0, Layout{}, errUnknownID
	}
	return s.m.revision, layout(n, depth, names), nil
}

func (s server) GetGroupProperties(ids []int32, names []string) ([]ItemProps, *dbus.Error) {
	s.m.mu.Lock()
	defer s.m.mu.Unlock()
	out := []ItemProps{}
	if len(ids) == 0 {
		for id := range s.m.nodes {
			ids = append(ids, id)
		}
	}
	for _, id := range ids {
		if n := s.m.nodes[id]; n != nil {
			out = append(out, ItemProps{ID: id, Props: filter(n.props, names)})
		}
	}
	return out, nil
}

func (s server) GetProperty(id int32, name string) (dbus.Variant, *dbus.Error) {
	s.m.mu.Lock()
	defer s.m.mu.Unlock()
	n := s.m.nodes[id]
	if n == nil {
		return dbus.Variant{}, errUnknownID
	}
	v, ok := n.props[name]
	if !ok {
		return dbus.Variant{}, dbus.NewError("com.canonical.dbusmenu.Error.UnknownProperty", []any{name})
	}
	return v, nil
}

func (s server) Event(id int32, eventID string, _ dbus.Variant, _ uint32) *dbus.Error {
	s.m.event(id, eventID)
	return nil
}

func (s server) EventGroup(events []Event) ([]int32, *dbus.Error) {
	for _, e := range events {
		s.m.event(e.ID, e.EventID)
	}
	return []int32{}, nil
}

func (s server) AboutToShow(id int32) (bool, *dbus.Error) {
	if id == 0 {
		s.m.opened()
	}
	return false, nil
}

func (s server) AboutToShowGroup(ids []int32) ([]int32, []int32, *dbus.Error) {
	for _, id := range ids {
		if id == 0 {
			s.m.opened()
		}
	}
	return []int32{}, []int32{}, nil
}

func (m *Menu) event(id int32, eventID string) {
	switch {
	case eventID == "clicked":
		m.clicked(id)
	case eventID == "opened" && id == 0:
		m.opened()
	case eventID == "closed" && id == 0 && m.onClose != nil:
		m.dispatch(m.onClose)
	}
}
