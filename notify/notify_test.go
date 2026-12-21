package notify

import (
	"context"
	"errors"
	"math"
	"testing"
)

func TestSystemErrorIsDenied(t *testing.T) {
	notAllowed := &SystemError{Domain: "UNErrorDomain", Code: 1, Message: "Notifications are not allowed for this application"}
	if !errors.Is(notAllowed, ErrDenied) {
		t.Error("UNErrorCodeNotificationsNotAllowed should match ErrDenied")
	}
	other := &SystemError{Domain: "UNErrorDomain", Code: 2, Message: "x"}
	if errors.Is(other, ErrDenied) {
		t.Error("other codes must not match ErrDenied")
	}
	if got := notAllowed.Error(); got != "notify: Notifications are not allowed for this application (UNErrorDomain 1)" {
		t.Errorf("Error() = %q", got)
	}
}

func TestSendRejectsBadValues(t *testing.T) {
	n := &Notifier{} // validation runs before the platform is touched
	for _, note := range []Notification{
		{Title: "x", Level: -1},
		{Title: "x", Level: LevelTimeSensitive + 1},
		{Title: "x", RelevanceScore: -0.1},
		{Title: "x", RelevanceScore: 1.5},
		{Title: "x", RelevanceScore: math.NaN()},
	} {
		if _, err := n.Send(context.Background(), note); err == nil {
			t.Errorf("Send(%+v) = nil error", note)
		}
	}
}

func TestLevelString(t *testing.T) {
	for l, want := range map[Level]string{LevelActive: "active", LevelPassive: "passive", LevelTimeSensitive: "time-sensitive", 9: "Level(9)"} {
		if got := l.String(); got != want {
			t.Errorf("%d.String() = %q, want %q", int(l), got, want)
		}
	}
}
