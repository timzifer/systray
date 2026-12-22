//go:build !darwin

package notify

import "context"

// platformNotifier is a placeholder until Windows and Linux land.
type platformNotifier struct{}

func newPlatformNotifier(*Notifier) (*platformNotifier, error) { return nil, ErrUnsupported }

func (*platformNotifier) authorize(context.Context) error          { return ErrUnsupported }
func (*platformNotifier) send(context.Context, Notification) error { return ErrUnsupported }
func (*platformNotifier) setCategories([]Category) error           { return ErrUnsupported }
func (*platformNotifier) delivered(context.Context) ([]string, error) {
	return nil, ErrUnsupported
}
func (*platformNotifier) remove([]string) {}
func (*platformNotifier) close()          {}
