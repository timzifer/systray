//go:build !darwin && !windows && !linux && !freebsd && !openbsd && !netbsd

package systray

// platformTray is a placeholder on platforms without a tray backend.
type platformTray struct{}

func newPlatformTray(*Tray) (*platformTray, error) { return nil, ErrUnsupported }

func (*platformTray) setIcon(Config)        {}
func (*platformTray) setTitle(Config)       {}
func (*platformTray) setTooltip(Config)     {}
func (*platformTray) setMenu(Config)        {}
func (*platformTray) setVisible(bool)       {}
func (*platformTray) bounds() (Rect, error) { return Rect{}, ErrUnsupported }
func (*platformTray) close()                {}
