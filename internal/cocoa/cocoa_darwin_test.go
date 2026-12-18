//go:build darwin

package cocoa

import "testing"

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
