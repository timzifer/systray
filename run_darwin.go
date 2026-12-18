//go:build darwin

package systray

import (
	"context"

	"github.com/ebitengine/purego/objc"

	"github.com/timzifer/systray/internal/cocoa"
)

const nsApplicationActivationPolicyAccessory = 1

func runLoop(ctx context.Context, fn func(context.Context) error) error {
	if err := cocoa.Bind(); err != nil {
		return err
	}
	if !cocoa.IsMainThread() {
		return ErrNotMainThread
	}
	app := objc.ID(cocoa.ClsNSApplication).Send(cocoa.SelSharedApplication)
	app.Send(cocoa.SelSetActivationPolicy, nsApplicationActivationPolicyAccessory)

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var fnErr error
	done := make(chan struct{})
	go func() {
		defer close(done)
		fnErr = fn(ctx)
	}()
	// Stop only once fn is back: it may still close trays on its way out, and
	// that needs the run loop. Ending ctx is how fn is asked to return.
	go func() {
		<-done
		cocoa.Async(func() { stopApp(app) })
	}()

	app.Send(cocoa.SelRun)

	<-done // closed already; orders the read of fnErr for the race detector
	return fnErr
}

// stopApp ends -[NSApplication run]. stop: only takes effect after the next
// event, so post an empty one.
func stopApp(app objc.ID) {
	app.Send(cocoa.SelStop, objc.ID(0))
	ev := objc.ID(cocoa.ClsNSEvent).Send(
		cocoa.SelOtherEventWithTypeLocationModifierFlagsTimestampWindowNumberContextSubtypeData1Data2,
		uint(nsEventTypeAppDefined), cocoa.Point{}, uint(0), float64(0), 0, objc.ID(0), int16(0), 0, 0,
	)
	app.Send(cocoa.SelPostEventAtStart, ev, true)
}
