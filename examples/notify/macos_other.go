//go:build !darwin

package main

import (
	"context"
	"fmt"

	"github.com/timzifer/systray/notify"
)

func platformOptions() []notify.Option    { return nil }
func requestOptions() []notify.SendOption { return nil }

func listDelivered(context.Context, *notify.Notifier) {
	fmt.Println("delivered: not available on this platform")
}
