//go:build !darwin

package systray

import "context"

// platformTray is a placeholder until the Windows and Linux backends land.
type platformTray struct{}

func newPlatformTray(*Tray) (*platformTray, error) { return nil, ErrUnsupported }

func (*platformTray) setIcon(Config)        {}
func (*platformTray) setTitle(Config)       {}
func (*platformTray) setTooltip(Config)     {}
func (*platformTray) setMenu(Config)        {}
func (*platformTray) setVisible(bool)       {}
func (*platformTray) bounds() (Rect, error) { return Rect{}, ErrUnsupported }
func (*platformTray) close()                {}

func runLoop(ctx context.Context, fn func(context.Context) error) error { return fn(ctx) }
