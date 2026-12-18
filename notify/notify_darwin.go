//go:build darwin

package notify

import (
	"context"
	"errors"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego/objc"

	"github.com/timzifer/systray/internal/objcbind"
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
	const name = "TSYNotifyDelegate"
	if objc.GetClass(name) != 0 {
		return errors.New("notify: Objective-C class " + name + " already registered")
	}
	var protocols []*objc.Protocol
	if p := objc.GetProtocol("UNUserNotificationCenterDelegate"); p != nil {
		protocols = append(protocols, p)
	}
	var err error
	delegateClass, err = objc.RegisterClass(name, u.ClsNSObject, protocols, nil, []objc.MethodDef{
		{
			// Show banners while the application is frontmost too; a tray
			// application often is, and would otherwise see nothing.
			Cmd: objc.RegisterName("userNotificationCenter:willPresentNotification:withCompletionHandler:"),
			Fn: func(_ objc.ID, _ objc.SEL, _, _ objc.ID, handler unsafe.Pointer) {
				objcbind.CallBlock(handler, unPresentationOptionBanner|unPresentationOptionList|unPresentationOptionSound)
			},
		},
		{
			Cmd: objc.RegisterName("userNotificationCenter:didReceiveNotificationResponse:withCompletionHandler:"),
			Fn: func(_ objc.ID, _ objc.SEL, _, response objc.ID, handler unsafe.Pointer) {
				defer objcbind.CallBlock(handler)
				action := response.Send(u.SelActionIdentifier)
				if !objc.Send[bool](action, u.SelIsEqualToString, objcbind.NSString(unDefaultActionIdentifier)) {
					return
				}
				id := objcbind.GoString(response.Send(u.SelNotification).Send(u.SelRequest).Send(u.SelIdentifier))
				activeMu.Lock()
				p := active
				activeMu.Unlock()
				if p != nil {
					p.n.clicked(id)
				}
			},
		},
	})
	return err
}

func newPlatformNotifier(n *Notifier) (*platformNotifier, error) {
	if err := u.Bind(); err != nil {
		return nil, err
	}
	var bundled bool
	objcbind.WithPool(func() {
		bundle := objc.ID(u.ClsNSBundle).Send(u.SelMainBundle)
		bundled = bundle != 0 && bundle.Send(u.SelBundleIdentifier) != 0
	})
	if !bundled {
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
	objcbind.WithPool(func() {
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
	objcbind.WithPool(func() {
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
	objcbind.WithPool(func() {
		content := objc.ID(u.ClsUNMutableNotificationContent).Send(u.SelAlloc).Send(u.SelInit)
		content.Send(u.SelSetTitle, objcbind.NSString(note.Title))
		if note.Subtitle != "" {
			content.Send(u.SelSetSubtitle, objcbind.NSString(note.Subtitle))
		}
		content.Send(u.SelSetBody, objcbind.NSString(note.Body))
		if !note.Silent {
			content.Send(u.SelSetSound, objc.ID(u.ClsUNNotificationSound).Send(u.SelDefaultSound))
		}
		req := objc.ID(u.ClsUNNotificationRequest).Send(u.SelRequestWithIdentifierContentTrigger,
			objcbind.NSString(note.ID), content, objc.ID(0))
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
	objcbind.WithPool(func() {
		objs := make([]objc.ID, len(ids))
		for i, id := range ids {
			objs[i] = objcbind.NSString(id)
		}
		arr := objc.ID(u.ClsNSArray).Send(u.SelArrayWithObjectsCount, unsafe.Pointer(&objs[0]), uint(len(objs)))
		p.center.Send(u.SelRemoveDeliveredNotificationsWithIdentifiers, arr)
		p.center.Send(u.SelRemovePendingNotificationRequestsWithIdentifiers, arr)
	})
}

func (p *platformNotifier) close() {
	activeMu.Lock()
	defer activeMu.Unlock()
	objcbind.WithPool(func() {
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
		Domain:  objcbind.GoString(e.Send(u.SelDomain)),
		Code:    objc.Send[int](e, u.SelCode),
		Message: objcbind.GoString(e.Send(u.SelLocalizedDescription)),
	}
}

// clicked queues OnClick for id. It moves to notify.go once a second
// backend reports clicks.
func (n *Notifier) clicked(id string) {
	if f := n.opts.OnClick; f != nil {
		n.events.Push(func() { f(id) })
	}
}
