// Command minimal is the smallest tray-only program: an icon, a menu with a
// checkbox and a submenu, a title that counts clicks, and the click position
// and icon bounds printed to stdout. "Badge" puts a green dot on the
// template icon with IconLayers.
//
//	CGO_ENABLED=0 go run ./examples/minimal
package main

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"log"
	"os"
	"os/signal"
	"runtime"
	"sync"

	"github.com/timzifer/systray"
)

// AppKit wants the main thread; Run checks that it got it.
func init() { runtime.LockOSThread() }

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	err := systray.Run(ctx, func(ctx context.Context) error {
		return app(ctx, stop)
	})
	if err != nil {
		log.Fatal(err)
	}
}

func app(ctx context.Context, quit func()) error {
	icon, err := systray.IconImage(ring(36, false))
	if err != nil {
		return err
	}
	badged, err := systray.IconLayers(ring(36, true), dot(36))
	if err != nil {
		return err
	}

	var (
		mu      sync.Mutex
		clicks  int
		checked bool
		badge   bool
		tray    *systray.Tray
	)
	var menu func() []systray.MenuItem
	menu = func() []systray.MenuItem {
		return []systray.MenuItem{
			{Label: "Hello from systray", Disabled: true},
			systray.Separator(),
			{Label: "Checkbox", Checked: checked, OnClick: func() {
				mu.Lock()
				checked = !checked
				mu.Unlock()
				if err := tray.SetMenu(menu()); err != nil {
					log.Print(err)
				}
			}},
			{Label: "Badge", Checked: badge, OnClick: func() {
				mu.Lock()
				badge = !badge
				on := badge
				mu.Unlock()
				i := icon.Template()
				if on {
					i = badged
				}
				if err := tray.SetIcon(i); err != nil {
					log.Print(err)
				}
				if err := tray.SetMenu(menu()); err != nil {
					log.Print(err)
				}
			}},
			{Label: "More", Submenu: []systray.MenuItem{
				{Label: "Print bounds", OnClick: func() {
					b, err := tray.Bounds()
					fmt.Printf("bounds: %+v err=%v\n", b, err)
				}},
				{Label: "Reset counter", OnClick: func() {
					mu.Lock()
					clicks = 0
					mu.Unlock()
					_ = tray.SetTitle("")
				}},
			}},
			systray.Separator(),
			{Label: "Quit", OnClick: quit},
		}
	}

	tray, err = systray.New(systray.Config{
		Icon:    icon.Template(),
		Tooltip: "systray minimal example",
		Menu:    menu(),
		OnClick: func(ev systray.ClickEvent) {
			mu.Lock()
			clicks++
			n := clicks
			mu.Unlock()
			fmt.Printf("click at %+v, icon at %+v\n", ev.Position, ev.Bounds)
			_ = tray.SetTitle(fmt.Sprint(n))
		},
		// No OnSecondaryClick: right click (or ctrl-click) opens the menu.
		OnMenuOpen: func() { fmt.Println("menu opens") },
	})
	if err != nil {
		return err
	}
	defer func() { _ = tray.Close() }()

	<-ctx.Done()
	return nil
}

// badgeAt is where the badge sits: bottom right, center and radius as
// fractions of the icon size.
const badgeX, badgeY, badgeR = 0.75, 0.75, 0.25

// ring draws a black ring on transparent ground - a template image. With
// cut, it leaves a transparent margin around the badge.
func ring(size int, cut bool) image.Image {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	c := float64(size-1) / 2
	outer, inner := c, c*0.55
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			dx, dy := float64(x)-c, float64(y)-c
			d := dx*dx + dy*dy
			if d <= outer*outer && d >= inner*inner && !(cut && inBadge(x, y, size, 1.4)) {
				img.Set(x, y, color.NRGBA{A: 255})
			}
		}
	}
	return img
}

// dot draws the badge: a green dot, the overlay of IconLayers.
func dot(size int) image.Image {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			if inBadge(x, y, size, 1) {
				img.Set(x, y, color.NRGBA{R: 0x30, G: 0xc8, B: 0x50, A: 255})
			}
		}
	}
	return img
}

// inBadge reports whether pixel x, y lies within scale times the badge's
// radius.
func inBadge(x, y, size int, scale float64) bool {
	s := float64(size)
	dx, dy := float64(x)+0.5-badgeX*s, float64(y)+0.5-badgeY*s
	r := badgeR * s * scale
	return dx*dx+dy*dy <= r*r
}
