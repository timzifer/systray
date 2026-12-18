package systray

import (
	"sync"
	"testing"
	"time"
)

func TestEventQueueOrderAndClose(t *testing.T) {
	q := newEventQueue()
	var mu sync.Mutex
	var got []int
	for i := range 100 {
		q.push(func() {
			mu.Lock()
			got = append(got, i)
			mu.Unlock()
		})
	}
	q.close()
	select {
	case <-q.done:
	case <-time.After(5 * time.Second):
		t.Fatal("queue did not drain after close")
	}
	if len(got) != 100 {
		t.Fatalf("ran %d callbacks, want 100", len(got))
	}
	for i, v := range got {
		if v != i {
			t.Fatalf("callback %d ran as #%d", v, i)
		}
	}
	q.push(func() { t.Error("callback ran after close") })
}

func TestEventQueueCloseFromCallback(t *testing.T) {
	q := newEventQueue()
	q.push(q.close)
	select {
	case <-q.done:
	case <-time.After(5 * time.Second):
		t.Fatal("close from a callback deadlocked")
	}
}
