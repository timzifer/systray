//go:build !darwin

package notify

import (
	"context"
	"errors"
	"fmt"
)

var (
	// ErrUnsupported is returned on platforms without an implementation yet.
	ErrUnsupported = errors.New("notify: not supported on this platform yet")
	// ErrNoBundle is returned by New on macOS when the process does not run
	// from an application bundle with a bundle identifier.
	ErrNoBundle = errors.New("notify: macOS notifications need an application bundle with a bundle identifier (see github.com/timzifer/go-macapp/cmd/bundle)")
	// ErrDenied is returned by Authorize when notifications are not allowed.
	ErrDenied = errors.New("notify: notifications are not allowed for this application")
	// ErrInUse is returned by New while another Notifier is open.
	ErrInUse = errors.New("notify: another Notifier is open")
	// ErrClosed is returned by methods of a closed Notifier.
	ErrClosed = errors.New("notify: notifier is closed")
)

// SystemError is an error the platform's notification service reported.
type SystemError struct {
	Domain  string
	Code    int
	Message string
}

func (e *SystemError) Error() string {
	return fmt.Sprintf("notify: %s (%s %d)", e.Message, e.Domain, e.Code)
}

// platformNew and platformSend get fields with the Windows and Linux
// backends.
type platformNew struct{} //nolint:unused // see above

type platformSend struct{} //nolint:unused // see above

// platformNotifier is a placeholder until Windows and Linux land.
type platformNotifier struct{}

func newPlatformNotifier(Options, newConfig) (*platformNotifier, error) {
	return nil, ErrUnsupported
}

func (*platformNotifier) authorize(context.Context) error { return ErrUnsupported }
func (*platformNotifier) send(context.Context, Notification, sendConfig) (string, error) {
	return "", ErrUnsupported
}
func (*platformNotifier) remove([]string) error { return ErrUnsupported }
func (*platformNotifier) close() error          { return nil }
