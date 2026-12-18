//go:build !darwin && !windows

package systray

// platformTray is a placeholder until the Linux backend lands.
type platformTray struct{}

func newPlatformTray(*Tray) (*platformTray, error) { return nil, ErrUnsupported }

func (*platformTray) setIcon(Config)        {}
func (*platformTray) setTitle(Config)       {}
func (*platformTray) setTooltip(Config)     {}
func (*platformTray) setMenu(Config)        {}
func (*platformTray) setVisible(bool)       {}
func (*platformTray) bounds() (Rect, error) { return Rect{}, ErrUnsupported }
func (*platformTray) close()                {}
