//go:build darwin

package systray

import (
	"context"

	"github.com/timzifer/appkit/app"
	"github.com/timzifer/appkit/mainthread"
)

// runLoop hands the main thread to appkit, the one place in the process
// that creates NSApp and drives its loop. A tray application has no Dock
// icon and no main menu: the activation policy is Accessory.
func runLoop(ctx context.Context, fn func(context.Context) error) error {
	if !mainthread.IsMainThread() {
		return ErrNotMainThread
	}
	if _, err := app.Install(app.Options{Policy: app.PolicyAccessory}); err != nil {
		return err
	}
	return mainthread.Run(ctx, fn)
}
