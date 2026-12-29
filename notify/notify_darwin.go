//go:build darwin

package notify

import (
	"context"

	appnotify "github.com/timzifer/go-macapp/notify"
)

// Errors. On macOS they are macapp/notify's, so errors.Is works with either.
var (
	// ErrUnsupported: the system lacks the UserNotifications API.
	ErrUnsupported = appnotify.ErrUnsupported
	// ErrNoBundle is returned by New when the process does not run from an
	// application bundle with a bundle identifier.
	ErrNoBundle = appnotify.ErrNoBundle
	// ErrDenied is returned by Authorize when notifications are not
	// allowed: the user or a policy refused, or macOS does not know the
	// application (a bundle under /tmp, for instance).
	ErrDenied = appnotify.ErrDenied
	// ErrInUse is returned by New while another Notifier is open: the
	// notification center has one delegate per process.
	ErrInUse = appnotify.ErrInUse
	// ErrClosed is returned by methods of a closed Notifier.
	ErrClosed = appnotify.ErrClosed
)

// SystemError is an error the notification center reported; errors.Is(err,
// ErrDenied) holds for its "not allowed" error.
type SystemError = appnotify.SystemError

// AppKitOptions changes the options New passes to macapp/notify, after the
// portable ones are set: for categories, OnResponse and whatever else
// macapp/notify offers. darwin only.
func AppKitOptions(fn func(*appnotify.Options)) Option {
	return Option{apply: func(c *newConfig) { c.platform.appkit = append(c.platform.appkit, fn) }}
}

// AppKitNote changes the notification Send passes to macapp/notify, after
// the portable fields and MacOS are set: for a Category and whatever else
// macapp/notify offers. darwin only.
func AppKitNote(fn func(*appnotify.Notification)) SendOption {
	return SendOption{apply: func(c *sendConfig) { c.platform.appkit = append(c.platform.appkit, fn) }}
}

// AppKit returns the macapp/notify Notifier behind n, for SetCategories,
// Delivered and the like. darwin only.
func (n *Notifier) AppKit() *appnotify.Notifier { return n.p.n }

type platformNew struct {
	appkit []func(*appnotify.Options)
}

type platformSend struct {
	appkit []func(*appnotify.Notification)
}

type platformNotifier struct {
	n *appnotify.Notifier
}

func newPlatformNotifier(opts Options, cfg newConfig) (*platformNotifier, error) {
	ao := appnotify.Options{OnClick: opts.OnClick}
	for _, fn := range cfg.platform.appkit {
		fn(&ao)
	}
	n, err := appnotify.New(ao)
	if err != nil {
		return nil, err
	}
	return &platformNotifier{n: n}, nil
}

func (p *platformNotifier) authorize(ctx context.Context) error { return p.n.Authorize(ctx) }

func (p *platformNotifier) send(ctx context.Context, note Notification, cfg sendConfig) (string, error) {
	return p.n.Send(ctx, appKitNote(note, cfg))
}

// appKitNote is the macapp/notify notification for note and cfg.
func appKitNote(note Notification, cfg sendConfig) appnotify.Notification {
	an := appnotify.Notification{ID: note.ID, Title: note.Title, Subtitle: note.Subtitle, Body: note.Body, Silent: note.Silent}
	if m := cfg.macOS; m != nil {
		an.Level = appKitLevel(m.Level)
		an.RelevanceScore = m.RelevanceScore
		an.Thread = m.Thread
	}
	for _, fn := range cfg.platform.appkit {
		fn(&an)
	}
	return an
}

// appKitLevel maps a Level; an unknown one stays unknown, so that
// macapp/notify's Send reports it.
func appKitLevel(l Level) appnotify.Level {
	switch l {
	case LevelActive:
		return appnotify.LevelActive
	case LevelPassive:
		return appnotify.LevelPassive
	case LevelTimeSensitive:
		return appnotify.LevelTimeSensitive
	}
	return appnotify.Level(-1)
}

func (p *platformNotifier) remove(ids []string) error { return p.n.Remove(ids...) }

func (p *platformNotifier) close() error { return p.n.Close() }
