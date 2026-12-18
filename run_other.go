//go:build !darwin

package systray

import "context"

// runLoop needs no loop off macOS: the Windows backend runs its own UI
// thread, D-Bus needs none.
func runLoop(ctx context.Context, fn func(context.Context) error) error { return fn(ctx) }
