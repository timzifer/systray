package notify

import (
	"errors"
	"testing"
	"time"

	"github.com/timzifer/systray/internal/eventq"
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

func TestValidateCategories(t *testing.T) {
	ok := []Category{
		{ID: "sign", Actions: []Action{{ID: "approve", Title: "Approve"}, {ID: "deny", Title: "Deny", Options: Destructive}}},
		{ID: "empty"},
	}
	if err := validateCategories(ok); err != nil {
		t.Errorf("valid categories: %v", err)
	}
	for name, cats := range map[string][]Category{
		"no category ID":   {{}},
		"category twice":   {{ID: "a"}, {ID: "a"}},
		"no action ID":     {{ID: "a", Actions: []Action{{Title: "x"}}}},
		"action twice":     {{ID: "a", Actions: []Action{{ID: "x"}, {ID: "x"}}}},
		"reserved default": {{ID: "a", Actions: []Action{{ID: DefaultAction}}}},
		"reserved dismiss": {{ID: "a", Actions: []Action{{ID: DismissAction}}}},
	} {
		if err := validateCategories(cats); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestRespond(t *testing.T) {
	type call struct {
		kind string
		r    Response
	}
	calls := make(chan call, 10)
	n := &Notifier{events: eventq.New(), opts: Options{
		OnClick:    func(id string) { calls <- call{"click", Response{ID: id}} },
		OnResponse: func(r Response) { calls <- call{"response", r} },
	}}
	defer n.events.Close()

	n.respond(Response{ID: "a", Action: DefaultAction})
	n.respond(Response{ID: "b", Action: "deny"})
	n.respond(Response{ID: "c", Action: DismissAction})
	n.respond(Response{ID: "d", Action: "reply", Text: "hi"})

	want := []call{
		{"click", Response{ID: "a"}},
		{"response", Response{ID: "a", Action: DefaultAction}},
		{"response", Response{ID: "b", Action: "deny"}},
		{"response", Response{ID: "c", Action: DismissAction}},
		{"response", Response{ID: "d", Action: "reply", Text: "hi"}},
	}
	for i, w := range want {
		select {
		case got := <-calls:
			if got != w {
				t.Errorf("call %d = %+v, want %+v", i, got, w)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("call %d did not come", i)
		}
	}
}
