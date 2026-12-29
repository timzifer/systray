// Package notify shows desktop notifications through one small API for
// every platform. It builds without cgo.
//
//	n, err := notify.New(notify.Options{OnClick: func(id string) { ... }})
//	if err != nil {
//		return err // macOS: ErrNoBundle unless the process runs from an .app
//	}
//	defer n.Close()
//	if err := n.Authorize(ctx); err != nil {
//		return err
//	}
//	id, err := n.Send(ctx, notify.Notification{Title: "Done", Body: "Build finished"})
//
// # Platforms
//
// On macOS it is a thin layer over github.com/timzifer/go-macapp/notify, which
// owns the notification center: notifications need an application bundle
// with a bundle identifier (New reports ErrNoBundle for a bare binary);
// github.com/timzifer/go-macapp/cmd/bundle wraps a binary into a minimal .app
// for development. The user has to allow notifications once; Authorize asks.
//
// Other platforms return ErrUnsupported for now.
//
// # Platform options
//
// What only one platform knows goes in an option, so the common API stays
// small. Options for a platform are accepted everywhere and ignored on the
// others, so no build tags are needed:
//
//	n.Send(ctx, note, notify.MacOS(notify.MacOSNote{Level: notify.LevelTimeSensitive, Thread: "approvals"}))
//
// For everything macapp/notify offers (categories, actions, text input,
// responses, Delivered), darwin builds also have AppKitOptions, AppKitNote
// and Notifier.AppKit; code that uses them needs a darwin build tag. A
// program that is macOS only can as well use macapp/notify directly.
package notify

import (
	"context"
	"fmt"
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
	// with that notification's ID. It runs on a goroutine of the library's,
	// one call at a time, never on the main thread.
	OnClick func(id string)
}

// Option is a platform option for New, such as AppKitOptions on darwin.
// Options for Windows and Linux follow with their backends.
type Option struct {
	apply func(*newConfig)
}

// SendOption is a platform option for Send, such as MacOS.
type SendOption struct {
	apply func(*sendConfig)
}

// newConfig and sendConfig collect the options. Each backend reads its own
// part; on a platform without a backend nothing reads them yet.
type newConfig struct {
	platform platformNew //nolint:unused // read by the darwin backend
}

type sendConfig struct {
	macOS    *MacOSNote
	platform platformSend //nolint:unused // read by the darwin backend
}

// MacOSNote holds what only macOS knows about a notification.
type MacOSNote struct {
	// Level is the interruption level. The zero value is LevelActive.
	Level Level
	// RelevanceScore, from 0 to 1, ranks the notification among the others
	// of this application in the notification summary. Zero leaves the
	// ranking to the system.
	RelevanceScore float64
	// Thread groups notifications: those with the same Thread are stacked
	// together. Empty: the system's default group.
	Thread string
}

// MacOS sets what only macOS knows about a notification. Other platforms
// ignore it.
func MacOS(m MacOSNote) SendOption {
	return SendOption{apply: func(c *sendConfig) { c.macOS = &m }}
}

// Level is the interruption level of a notification (MacOSNote.Level).
type Level int

const (
	// LevelActive shows the notification right away, except during a Focus
	// that does not allow this application. The default.
	LevelActive Level = iota
	// LevelPassive adds the notification to the list without a banner,
	// sound or lighting up the screen.
	LevelPassive
	// LevelTimeSensitive breaks through a Focus. On macOS it needs the
	// entitlement com.apple.developer.usernotifications.time-sensitive and
	// a provisioning profile; see github.com/timzifer/go-macapp/notify.
	// Without the entitlement it is delivered as LevelActive.
	LevelTimeSensitive
)

func (l Level) String() string {
	switch l {
	case LevelActive:
		return "active"
	case LevelPassive:
		return "passive"
	case LevelTimeSensitive:
		return "time-sensitive"
	}
	return fmt.Sprintf("Level(%d)", int(l))
}

// Notifier sends notifications. A process has at most one open Notifier.
type Notifier struct {
	p *platformNotifier
}

// New opens the Notifier of this process. platform options apply on their
// platform and are ignored elsewhere.
func New(opts Options, platform ...Option) (*Notifier, error) {
	var cfg newConfig
	for _, o := range platform {
		if o.apply != nil {
			o.apply(&cfg)
		}
	}
	p, err := newPlatformNotifier(opts, cfg)
	if err != nil {
		return nil, err
	}
	return &Notifier{p: p}, nil
}

// Authorize asks the user to allow notifications, the first time only: later
// calls report the stored decision without asking. It returns ErrDenied when
// notifications are not allowed.
func (n *Notifier) Authorize(ctx context.Context) error { return n.p.authorize(ctx) }

// Send shows a notification and returns its ID. platform options apply on
// their platform and are ignored elsewhere.
func (n *Notifier) Send(ctx context.Context, note Notification, platform ...SendOption) (string, error) {
	var cfg sendConfig
	for _, o := range platform {
		if o.apply != nil {
			o.apply(&cfg)
		}
	}
	return n.p.send(ctx, note, cfg)
}

// Remove withdraws notifications by ID, shown or still pending.
func (n *Notifier) Remove(ids ...string) error { return n.p.remove(ids) }

// Close gives up the notification center. Notifications already shown stay;
// clicks on them are no longer reported. Close is idempotent.
func (n *Notifier) Close() error { return n.p.close() }
