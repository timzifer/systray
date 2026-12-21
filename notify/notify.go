// Package notify shows desktop notifications. It builds without cgo.
//
// On macOS it uses UNUserNotificationCenter, which only serves processes
// inside an application bundle with a bundle identifier: New reports
// ErrNoBundle for a bare binary (go run, go build).
// github.com/timzifer/appkit/cmd/bundle wraps a binary into a minimal .app
// for development. The user has to allow
// notifications once; Authorize asks.
//
// Other platforms return ErrUnsupported for now.
package notify

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/timzifer/systray/internal/eventq"
)

var (
	// ErrUnsupported is returned on platforms without an implementation yet.
	ErrUnsupported = errors.New("notify: not supported on this platform yet")
	// ErrNoBundle is returned by New on macOS when the process does not run
	// from an application bundle with a bundle identifier.
	ErrNoBundle = errors.New("notify: macOS notifications need an application bundle with a bundle identifier (see github.com/timzifer/appkit/cmd/bundle)")
	// ErrDenied is returned by Authorize when notifications are not allowed:
	// the user or a policy refused, or macOS does not know the application
	// at all. The latter happens for bundles it cannot register, such as one
	// under /tmp; build into ~/Applications or another regular folder.
	ErrDenied = errors.New("notify: notifications are not allowed for this application")
	// ErrInUse is returned by New while another Notifier is open: the
	// notification center has one delegate per process.
	ErrInUse = errors.New("notify: another Notifier is open")
	// ErrClosed is returned by methods of a closed Notifier.
	ErrClosed = errors.New("notify: notifier is closed")
)

// Notification is one notification.
type Notification struct {
	// ID identifies the notification. A new notification with the ID of an
	// earlier one replaces it. Empty: Send picks a unique ID.
	ID       string
	Title    string
	Subtitle string
	Body     string
	// Silent suppresses the sound.
	Silent bool
}

// Options configure a Notifier.
type Options struct {
	// OnClick runs when the user clicks a notification of this process,
	// with that notification's ID. It runs on a goroutine of the Notifier,
	// one call at a time.
	OnClick func(id string)
}

// Notifier sends notifications. A process has at most one open Notifier.
type Notifier struct {
	mu     sync.Mutex
	closed bool
	opts   Options
	events *eventq.Queue
	p      *platformNotifier
}

// New opens the Notifier of this process.
func New(opts Options) (*Notifier, error) {
	n := &Notifier{opts: opts, events: eventq.New()}
	p, err := newPlatformNotifier(n)
	if err != nil {
		n.events.Close()
		return nil, err
	}
	n.p = p
	return n, nil
}

// Authorize asks the user to allow notifications, the first time only: later
// calls report the stored decision without asking. It returns ErrDenied when
// notifications are not allowed.
func (n *Notifier) Authorize(ctx context.Context) error {
	if err := n.check(); err != nil {
		return err
	}
	return n.p.authorize(ctx)
}

// Send shows a notification and returns its ID.
func (n *Notifier) Send(ctx context.Context, note Notification) (string, error) {
	if err := n.check(); err != nil {
		return "", err
	}
	if note.ID == "" {
		note.ID = newID()
	}
	return note.ID, n.p.send(ctx, note)
}

// Remove withdraws notifications by ID, shown or still pending.
func (n *Notifier) Remove(ids ...string) error {
	if err := n.check(); err != nil {
		return err
	}
	if len(ids) == 0 {
		return nil
	}
	n.p.remove(ids)
	return nil
}

// Close releases the notification center's delegate. Notifications already
// shown stay; clicks on them are no longer reported. Close is idempotent.
func (n *Notifier) Close() error {
	n.mu.Lock()
	if n.closed {
		n.mu.Unlock()
		return nil
	}
	n.closed = true
	n.mu.Unlock()
	n.p.close()
	n.events.Close()
	return nil
}

func (n *Notifier) check() error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.closed {
		return ErrClosed
	}
	return nil
}

// SystemError is an error the platform's notification service reported.
type SystemError struct {
	Domain  string // macOS: the NSError domain, e.g. UNErrorDomain
	Code    int
	Message string
}

func (e *SystemError) Error() string {
	return fmt.Sprintf("notify: %s (%s %d)", e.Message, e.Domain, e.Code)
}

// Is makes errors.Is(err, ErrDenied) hold for the service's own "not
// allowed" error.
func (e *SystemError) Is(target error) bool {
	return target == ErrDenied && e.Domain == "UNErrorDomain" && e.Code == unErrorCodeNotificationsNotAllowed
}

// unErrorCodeNotificationsNotAllowed is UNErrorCodeNotificationsNotAllowed.
const unErrorCodeNotificationsNotAllowed = 1
