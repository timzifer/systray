//go:build darwin

package notify

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego/objc"

	"github.com/timzifer/appkit/bundle"
	akobjc "github.com/timzifer/appkit/objc"

	u "github.com/timzifer/systray/internal/unotify"
)

// UserNotifications constants.
const (
	unAuthorizationOptionBadge = 1 << 0
	unAuthorizationOptionSound = 1 << 1
	unAuthorizationOptionAlert = 1 << 2

	unPresentationOptionSound  = 1 << 1
	unPresentationOptionList   = 1 << 3
	unPresentationOptionBanner = 1 << 4

	unDefaultActionIdentifier = "com.apple.UNNotificationDefaultActionIdentifier"
)

// unInterruptionLevel maps a Level to UNNotificationInterruptionLevel
// (passive 0, active 1, timeSensitive 2, critical 3).
func unInterruptionLevel(l Level) uint {
	switch l {
	case LevelPassive:
		return 0
	case LevelTimeSensitive:
		return 2
	}
	return 1
}

var (
	delegateOnce  sync.Once
	delegateErr   error
	delegateClass objc.Class

	// active is the open Notifier's platform side; the delegate reports to it.
	activeMu sync.Mutex
	active   *platformNotifier
)

type platformNotifier struct {
	n        *Notifier
	center   objc.ID // not owned: the process-wide notification center
	delegate objc.ID // retained; the center holds its delegate weakly
}

func registerDelegate() error {
	var err error
	delegateClass, err = akobjc.RegisterClass(akobjc.ClassDef{
		Name:      "TSYNotifyDelegate",
		Super:     u.ClsNSObject,
		Protocols: []string{"UNUserNotificationCenterDelegate"},
		Methods: []objc.MethodDef{
			{
				// Show banners while the application is frontmost too; a tray
				// application often is, and would otherwise see nothing.
				Cmd: objc.RegisterName("userNotificationCenter:willPresentNotification:withCompletionHandler:"),
				Fn: func(_ objc.ID, _ objc.SEL, _, _ objc.ID, handler unsafe.Pointer) {
					akobjc.CallBlock(handler, unPresentationOptionBanner|unPresentationOptionList|unPresentationOptionSound)
				},
			},
			{
				Cmd: objc.RegisterName("userNotificationCenter:didReceiveNotificationResponse:withCompletionHandler:"),
				Fn: func(_ objc.ID, _ objc.SEL, _, response objc.ID, handler unsafe.Pointer) {
					defer akobjc.CallBlock(handler)
					action := response.Send(u.SelActionIdentifier)
					if !objc.Send[bool](action, u.SelIsEqualToString, akobjc.NSString(unDefaultActionIdentifier)) {
						return
					}
					id := akobjc.GoString(response.Send(u.SelNotification).Send(u.SelRequest).Send(u.SelIdentifier))
					activeMu.Lock()
					p := active
					activeMu.Unlock()
					if p != nil {
						p.n.clicked(id)
					}
				},
			},
		},
	})
	if errors.Is(err, akobjc.ErrClassExists) {
		// Another copy of this package in the same binary registered it.
		return fmt.Errorf("notify: %w", err)
	}
	return err
}

func newPlatformNotifier(n *Notifier) (*platformNotifier, error) {
	if err := u.Bind(); err != nil {
		return nil, err
	}
	if bundle.Identifier() == "" {
		// Without a bundle identifier currentNotificationCenter raises an
		// Objective-C exception and the process dies; stop here instead.
		return nil, ErrNoBundle
	}
	delegateOnce.Do(func() { delegateErr = registerDelegate() })
	if delegateErr != nil {
		return nil, delegateErr
	}

	activeMu.Lock()
	defer activeMu.Unlock()
	if active != nil {
		return nil, ErrInUse
	}
	p := &platformNotifier{n: n}
	akobjc.WithPool(func() {
		p.center = objc.ID(u.ClsUNUserNotificationCenter).Send(u.SelCurrentNotificationCenter)
		p.delegate = objc.ID(delegateClass).Send(u.SelAlloc).Send(u.SelInit)
		p.center.Send(u.SelSetDelegate, p.delegate)
	})
	active = p
	return p, nil
}

func (p *platformNotifier) authorize(ctx context.Context) error {
	type result struct {
		granted bool
		err     error
	}
	done := make(chan result, 1)
	block := objc.NewBlock(func(_ objc.Block, granted bool, nsErr objc.ID) {
		done <- result{granted, nsError(nsErr)}
	})
	akobjc.WithPool(func() {
		p.center.Send(u.SelRequestAuthorizationWithOptionsCompletionHandler,
			uint(unAuthorizationOptionAlert|unAuthorizationOptionSound|unAuthorizationOptionBadge), block)
	})
	block.Release() // the center keeps its own copy until it called it
	select {
	case r := <-done:
		if r.err != nil {
			return r.err // a *SystemError; "not allowed" matches ErrDenied
		}
		if !r.granted {
			return ErrDenied
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (p *platformNotifier) send(ctx context.Context, note Notification) error {
	done := make(chan error, 1)
	block := objc.NewBlock(func(_ objc.Block, nsErr objc.ID) {
		done <- nsError(nsErr)
	})
	akobjc.WithPool(func() {
		content := objc.ID(u.ClsUNMutableNotificationContent).Send(u.SelAlloc).Send(u.SelInit)
		content.Send(u.SelSetTitle, akobjc.NSString(note.Title))
		if note.Subtitle != "" {
			content.Send(u.SelSetSubtitle, akobjc.NSString(note.Subtitle))
		}
		content.Send(u.SelSetBody, akobjc.NSString(note.Body))
		if !note.Silent {
			content.Send(u.SelSetSound, objc.ID(u.ClsUNNotificationSound).Send(u.SelDefaultSound))
		}
		content.Send(u.SelSetInterruptionLevel, unInterruptionLevel(note.Level))
		if note.RelevanceScore != 0 {
			content.Send(u.SelSetRelevanceScore, note.RelevanceScore)
		}
		req := objc.ID(u.ClsUNNotificationRequest).Send(u.SelRequestWithIdentifierContentTrigger,
			akobjc.NSString(note.ID), content, objc.ID(0))
		content.Send(u.SelRelease)
		p.center.Send(u.SelAddNotificationRequestWithCompletionHandler, req, block)
	})
	block.Release()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (p *platformNotifier) remove(ids []string) {
	akobjc.WithPool(func() {
		objs := make([]objc.ID, len(ids))
		for i, id := range ids {
			objs[i] = akobjc.NSString(id)
		}
		arr := objc.ID(u.ClsNSArray).Send(u.SelArrayWithObjectsCount, unsafe.Pointer(&objs[0]), uint(len(objs)))
		p.center.Send(u.SelRemoveDeliveredNotificationsWithIdentifiers, arr)
		p.center.Send(u.SelRemovePendingNotificationRequestsWithIdentifiers, arr)
	})
}

func (p *platformNotifier) close() {
	activeMu.Lock()
	defer activeMu.Unlock()
	akobjc.WithPool(func() {
		p.center.Send(u.SelSetDelegate, objc.ID(0))
		p.delegate.Send(u.SelRelease)
	})
	p.delegate = 0
	if active == p {
		active = nil
	}
}

// nsError turns an NSError into a *SystemError; nil stays nil.
func nsError(e objc.ID) error {
	if e == 0 {
		return nil
	}
	return &SystemError{
		Domain:  akobjc.GoString(e.Send(u.SelDomain)),
		Code:    objc.Send[int](e, u.SelCode),
		Message: akobjc.GoString(e.Send(u.SelLocalizedDescription)),
	}
}

// clicked queues OnClick for id. It moves to notify.go once a second
// backend reports clicks.
func (n *Notifier) clicked(id string) {
	if f := n.opts.OnClick; f != nil {
		n.events.Push(func() { f(id) })
	}
}
