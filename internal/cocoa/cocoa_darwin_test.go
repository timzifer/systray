//go:build darwin

package cocoa

import (
	"testing"
	"time"
)

// TestBind checks symbols.txt against the AppKit of the machine running the
// test. It needs no window server.
func TestBind(t *testing.T) {
	if err := Bind(); err != nil {
		t.Fatal(err)
	}
	for _, c := range symbols.Classes {
		if *c.Ptr == 0 {
			t.Errorf("class %s unresolved", c.Name)
		}
	}
}

func TestDoTimeoutWithoutRunLoop(t *testing.T) {
	if err := Bind(); err != nil {
		t.Fatal(err)
	}
	// Tests do not run on the main thread and nobody runs the main loop, so
	// DoTimeout has to give up rather than hang.
	if IsMainThread() {
		t.Skip("test runs on the main thread")
	}
	ran := false
	if err := DoTimeout(func() { ran = true }, 50*time.Millisecond); err != ErrTimeout {
		t.Fatalf("DoTimeout = %v, want ErrTimeout", err)
	}
	if ran {
		t.Fatal("job ran after DoTimeout gave up")
	}
}
