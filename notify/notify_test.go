package notify

import (
	"errors"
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
