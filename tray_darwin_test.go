//go:build darwin

package systray

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/ebitengine/purego/objc"

	"github.com/timzifer/appkit/mainthread"
	akobjc "github.com/timzifer/appkit/objc"
)

func init() { runtime.LockOSThread() }

func TestMain(m *testing.M) {
	code := 1
	if err := Run(context.Background(), func(context.Context) error {
		code = m.Run()
		return nil
	}); err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
	os.Exit(code)
}

var (
	selDelegate    = objc.RegisterName("delegate")
	selWillOpen    = objc.RegisterName("menuWillOpen:")
	selDidClose    = objc.RegisterName("menuDidClose:")
	selNumberItems = objc.RegisterName("numberOfItems")
	selItemAt      = objc.RegisterName("itemAtIndex:")
	selTitle       = objc.RegisterName("title")
	selPerformAt   = objc.RegisterName("performActionForItemAtIndex:")
)

// menuTester drives the tray's NSMenu the way AppKit does. Main thread
// only, like the menu itself.
type menuTester struct {
	t  *testing.T
	tr *Tray
	// shown is the NSMenu that open put on screen: AppKit keeps showing
	// it whatever the tray does meanwhile, so the checks look at it.
	shown *objc.ID
}

func (m menuTester) ns() objc.ID {
	if *m.shown != 0 {
		return *m.shown
	}
	return m.tr.p.menuID()
}

// open and close send what NSMenu sends its delegate around tracking.
func (m menuTester) open() {
	m.do(func(ns objc.ID) {
		*m.shown = ns
		ns.Send(selDelegate).Send(selWillOpen, ns)
	})
}

// close also checks that the status item still has the menu that was shown.
func (m menuTester) close() {
	m.t.Helper()
	var cur objc.ID
	m.do(func(ns objc.ID) {
		ns.Send(selDelegate).Send(selDidClose, ns)
		cur = m.tr.p.menuID()
	})
	if cur != *m.shown {
		m.t.Fatal("the tray replaced the NSMenu that was on screen")
	}
}

func (m menuTester) click(i int) { m.do(func(ns objc.ID) { ns.Send(selPerformAt, i) }) }

// titles returns the labels of the top-level entries.
func (m menuTester) titles() []string {
	var out []string
	m.do(func(ns objc.ID) {
		n := objc.Send[int](ns, selNumberItems)
		for i := range n {
			out = append(out, akobjc.GoString(ns.Send(selItemAt, i).Send(selTitle)))
		}
	})
	return out
}

func (m menuTester) do(fn func(ns objc.ID)) {
	m.t.Helper()
	var ns objc.ID
	mainthread.Do(func() {
		if ns = m.ns(); ns != 0 {
			fn(ns)
		}
	})
	if ns == 0 {
		m.t.Fatal("tray has no menu")
	}
}

func expect(t *testing.T, ch <-chan string, want string) {
	t.Helper()
	select {
	case got := <-ch:
		if got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("no %q", want)
	}
}

// waitTitles waits for the main queue to apply what waited for the close.
func waitTitles(t *testing.T, m menuTester, want string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		got := fmt.Sprint(m.titles())
		if got == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("menu shows %s, want %s", got, want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func newTestTray(t *testing.T, events chan string) (*Tray, menuTester) {
	t.Helper()
	tr, err := New(Config{
		Title:       "test",
		Menu:        []MenuItem{{Label: "Old", OnClick: func() { events <- "old" }}},
		OnMenuClose: func() { events <- "close" },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tr.Close() })
	return tr, menuTester{t: t, tr: tr, shown: new(objc.ID)}
}

// TestSetMenuWhileOpenSameShape: an update that keeps the structure shows
// in the open menu at once, and its clicks run the new handlers (issue #8).
func TestSetMenuWhileOpenSameShape(t *testing.T) {
	events := make(chan string, 8)
	tr, m := newTestTray(t, events)

	m.open()
	if err := tr.SetMenu([]MenuItem{{Label: "New", OnClick: func() { events <- "new" }}}); err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(m.titles()); got != "[New]" {
		t.Fatalf("open menu shows %s, want [New]", got)
	}
	m.click(0)
	expect(t, events, "new")
	m.close()
	expect(t, events, "close")
}

// TestSetMenuWhileOpenNewShape: an update that changes the structure leaves
// the open menu working and applies when it has closed (issue #8).
func TestSetMenuWhileOpenNewShape(t *testing.T) {
	events := make(chan string, 8)
	tr, m := newTestTray(t, events)

	m.open()
	if err := tr.SetMenu([]MenuItem{
		{Label: "A", OnClick: func() { events <- "a" }},
		Separator(),
		{Label: "B", OnClick: func() { events <- "b" }},
	}); err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(m.titles()); got != "[Old]" {
		t.Fatalf("open menu shows %s, want [Old]", got)
	}
	m.click(0)
	expect(t, events, "old")

	m.close()
	expect(t, events, "close")
	waitTitles(t, m, "[A  B]")
	m.click(2)
	expect(t, events, "b")
}

// TestSetMenuEmpty: an empty menu removes it, a later one brings it back.
func TestSetMenuEmpty(t *testing.T) {
	events := make(chan string, 8)
	tr, m := newTestTray(t, events)
	if err := tr.SetMenu(nil); err != nil {
		t.Fatal(err)
	}
	var ns objc.ID
	mainthread.Do(func() { ns = m.ns() })
	if ns != 0 {
		t.Fatal("empty SetMenu kept the menu")
	}
	if err := tr.SetMenu([]MenuItem{{Label: "Back"}}); err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(m.titles()); got != "[Back]" {
		t.Fatalf("menu shows %s, want [Back]", got)
	}
}
