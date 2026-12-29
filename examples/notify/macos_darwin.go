//go:build darwin

package main

import (
	"context"
	"fmt"
	"time"

	appnotify "github.com/timzifer/go-macapp/notify"

	"github.com/timzifer/systray/notify"
)

// platformOptions registers a category with actions and prints every
// response.
func platformOptions() []notify.Option {
	return []notify.Option{notify.AppKitOptions(func(o *appnotify.Options) {
		o.OnResponse = func(r appnotify.Response) { fmt.Printf("response: %+v\n", r) }
		o.Categories = []appnotify.Category{{
			ID: "request",
			Actions: []appnotify.Action{
				{ID: "approve-5m", Title: "Approve for 5 min", Icon: "checkmark"},
				{ID: "approve-1h", Title: "Approve for 1 h", Icon: "checkmark"},
				{ID: "label", Title: "Approve with a note…", Input: &appnotify.TextInput{ButtonTitle: "Approve", Placeholder: "Why?"}},
				{ID: "deny", Title: "Deny", Options: appnotify.Destructive, Icon: "xmark"},
			},
			// Report a swiped-away request as DismissAction.
			Options: appnotify.CustomDismissAction,
		}}
	})}
}

// requestOptions sends a notification in the "request" category, stacked
// with the other requests.
func requestOptions() []notify.SendOption {
	return []notify.SendOption{
		notify.MacOS(notify.MacOSNote{Thread: "requests"}),
		notify.AppKitNote(func(n *appnotify.Notification) { n.Category = "request" }),
	}
}

func listDelivered(ctx context.Context, n *notify.Notifier) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	ids, err := n.AppKit().Delivered(ctx)
	fmt.Println("delivered:", ids, err)
}
