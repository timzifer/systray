// Command notify is a tray icon whose menu sends notifications. macOS only
// shows notifications for an application bundle, so build and wrap it:
//
//	go build -o build/notify-demo ./examples/notify
//	go run github.com/timzifer/go-macapp/cmd/bundle@latest -id dev.timzifer.systray.notify -o ~/Applications/NotifyDemo.app build/notify-demo
//	~/Applications/NotifyDemo.app/Contents/MacOS/notify-demo
//
// Not /tmp: macOS may refuse to register a bundle there, and Authorize then
// fails with "not allowed" without asking.
//
// The first start asks for permission; System Settings → Notifications →
// NotifyDemo changes it later.
//
// main.go uses the portable API; macos_darwin.go adds what only macOS
// offers (a category with actions and text input, the responses) through
// notify.AppKitOptions and notify.AppKitNote.
package main

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"log"
	"os"
	"os/signal"
	"runtime"
	"sync/atomic"
	"time"

	"github.com/timzifer/systray"
	"github.com/timzifer/systray/notify"
)

func init() { runtime.LockOSThread() }

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := systray.Run(ctx, func(ctx context.Context) error { return app(ctx, stop) }); err != nil {
		log.Fatal(err)
	}
}

func app(ctx context.Context, quit func()) error {
	n, err := notify.New(notify.Options{
		OnClick: func(id string) { fmt.Println("clicked:", id) },
	}, platformOptions()...)
	if errors.Is(err, notify.ErrNoBundle) {
		return fmt.Errorf("%w\nsee the comment at the top of examples/notify/main.go", err)
	}
	if err != nil {
		return err
	}
	defer func() { _ = n.Close() }()

	authCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	err = n.Authorize(authCtx)
	cancel()
	fmt.Println("authorize:", err)

	var count atomic.Int64
	send := func(note notify.Notification, opts ...notify.SendOption) {
		sendCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		id, err := n.Send(sendCtx, note, opts...)
		fmt.Printf("sent %s: %v\n", id, err)
	}

	icon, err := systray.IconImage(bell(36))
	if err != nil {
		return err
	}
	tray, err := systray.New(systray.Config{
		Icon:    icon.Template(),
		Tooltip: "notify example",
		Menu: []systray.MenuItem{
			{Label: "Send notification", OnClick: func() {
				k := count.Add(1)
				send(notify.Notification{
					Title: "Hello from systray",
					Body:  fmt.Sprintf("Notification #%d. Click it.", k),
				})
			}},
			{Label: "Send silent, with subtitle", OnClick: func() {
				send(notify.Notification{Title: "Quiet", Subtitle: "no sound", Body: "This one makes no sound.", Silent: true})
			}},
			{Label: "Replace \"status\"", OnClick: func() {
				send(notify.Notification{ID: "status", Title: "Status", Body: "Updated at " + time.Now().Format(time.TimeOnly)})
			}},
			{Label: "Remove \"status\"", OnClick: func() { _ = n.Remove("status") }},
			{Label: "Send time-sensitive in 10 s", OnClick: func() {
				// Breaks through a Focus only with the entitlement and a
				// provisioning profile (macapp/cmd/bundle -profile); without,
				// macOS delivers it as an ordinary notification.
				time.AfterFunc(10*time.Second, func() {
					send(notify.Notification{Title: "Time sensitive", Body: "Sent 10 s ago, maybe during a Focus."},
						notify.MacOS(notify.MacOSNote{Level: notify.LevelTimeSensitive}))
				})
			}},
			{Label: "Send passive", OnClick: func() {
				send(notify.Notification{Title: "Passive", Body: "In the list only, no banner."},
					notify.MacOS(notify.MacOSNote{Level: notify.LevelPassive}))
			}},
			{Label: "Send request with actions", OnClick: func() {
				k := count.Add(1)
				send(notify.Notification{
					Title: "Request",
					Body:  fmt.Sprintf("Request #%d. Hover for Options, or switch the style to Alerts.", k),
				}, requestOptions()...)
			}},
			{Label: "List delivered", OnClick: func() { listDelivered(ctx, n) }},
			systray.Separator(),
			{Label: "Quit", OnClick: quit},
		},
	})
	if err != nil {
		return err
	}
	defer func() { _ = tray.Close() }()

	<-ctx.Done()
	return nil
}

// bell draws a crude bell as a template image.
func bell(size int) image.Image {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	s := float64(size)
	black := color.NRGBA{A: 255}
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			fx, fy := float64(x)/s, float64(y)/s
			body := fy > 0.15 && fy < 0.75 && abs(fx-0.5) < 0.12+0.25*(fy-0.15)
			rim := fy >= 0.75 && fy < 0.82 && abs(fx-0.5) < 0.42
			clapper := fy >= 0.85 && fy < 0.95 && abs(fx-0.5) < 0.08
			if body || rim || clapper {
				img.Set(x, y, black)
			}
		}
	}
	return img
}

func abs(f float64) float64 {
	if f < 0 {
		return -f
	}
	return f
}
