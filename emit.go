//go:build darwin || windows || linux || freebsd || openbsd || netbsd

package systray

// emit queues a callback on the tray's event goroutine. Backends call it
// from the UI thread, which must never wait for user code.
func (t *Tray) emit(fn func()) {
	if fn != nil {
		t.events.Push(fn)
	}
}
