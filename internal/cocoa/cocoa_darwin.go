//go:build darwin

// Package cocoa is the thin AppKit layer the tray is built on: the generated
// class/selector table (zsymbols_darwin.go), its verification, main-thread
// dispatch through libdispatch, and a few value helpers. Everything goes
// through purego, so the package builds with CGO_ENABLED=0.
package cocoa

import (
	"errors"
	"fmt"
	"structs"
	"sync"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

const (
	appKitPath    = "/System/Library/Frameworks/AppKit.framework/AppKit"
	libSystemPath = "/usr/lib/libSystem.B.dylib"
)

type classSlot struct {
	name string
	ptr  *objc.Class
}

type selectorSlot struct {
	name string
	ptr  *objc.SEL
}

type check struct {
	class  *objc.Class
	sel    *objc.SEL
	static bool
	spell  string
}

var (
	bindOnce sync.Once
	bindErr  error

	dispatchAsyncF func(queue, ctx, fn uintptr)
	pthreadMainNP  func() int32
	mainQueue      uintptr
	dispatchTramp  uintptr
)

// Bind loads AppKit, resolves every class and selector of symbols.txt and
// verifies that each listed class answers each listed selector. It is safe to
// call from any thread and any number of times; the first call decides.
func Bind() error {
	bindOnce.Do(func() { bindErr = bind() })
	return bindErr
}

func bind() error {
	if _, err := purego.Dlopen(appKitPath, purego.RTLD_GLOBAL|purego.RTLD_NOW); err != nil {
		return fmt.Errorf("systray: loading AppKit: %w", err)
	}
	libSystem, err := purego.Dlopen(libSystemPath, purego.RTLD_GLOBAL|purego.RTLD_NOW)
	if err != nil {
		return fmt.Errorf("systray: loading libSystem: %w", err)
	}
	// dispatch_get_main_queue() is a macro for &_dispatch_main_q.
	if mainQueue, err = purego.Dlsym(libSystem, "_dispatch_main_q"); err != nil {
		return fmt.Errorf("systray: resolving the main dispatch queue: %w", err)
	}
	for _, fn := range []struct {
		ptr  any
		name string
	}{
		{&dispatchAsyncF, "dispatch_async_f"},
		{&pthreadMainNP, "pthread_main_np"},
	} {
		if _, err := purego.Dlsym(libSystem, fn.name); err != nil {
			return fmt.Errorf("systray: resolving %s: %w", fn.name, err)
		}
		purego.RegisterLibFunc(fn.ptr, libSystem, fn.name)
	}
	dispatchTramp = purego.NewCallback(runDispatched)

	var missing []string
	for _, c := range classTable {
		*c.ptr = objc.GetClass(c.name)
		if *c.ptr == 0 {
			missing = append(missing, "class "+c.name)
		}
	}
	for _, s := range selectorTable {
		*s.ptr = objc.RegisterName(s.name)
	}
	if len(missing) > 0 {
		return fmt.Errorf("systray: AppKit lacks %v", missing)
	}
	for _, c := range checkTable {
		probe := SelInstancesRespondToSelector
		if c.static {
			probe = SelRespondsToSelector
		}
		if !objc.Send[bool](objc.ID(*c.class), probe, *c.sel) {
			missing = append(missing, c.spell)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("systray: AppKit does not answer %v", missing)
	}
	return nil
}

// IsMainThread reports whether the caller runs on the process main thread.
// Only meaningful after Bind.
func IsMainThread() bool { return pthreadMainNP() != 0 }

// ErrTimeout is returned by DoTimeout when the main queue did not run the
// function in time - nobody is running the main run loop.
var ErrTimeout = errors.New("systray: main run loop did not respond")

type job struct {
	fn   func()
	done chan any // receives the recovered panic value, or nil
}

var (
	jobsMu sync.Mutex
	jobs   = map[uintptr]*job{}
	nextID uintptr
)

// runDispatched is the dispatch_function_t handed to dispatch_async_f. The
// context is a key into jobs, never a Go pointer.
func runDispatched(ctx uintptr) {
	jobsMu.Lock()
	j := jobs[ctx]
	delete(jobs, ctx)
	jobsMu.Unlock()
	if j == nil {
		return // the waiter gave up (DoTimeout)
	}
	j.done <- runPooled(j.fn)
}

// runPooled runs fn inside an autorelease pool and returns what it panicked
// with, if anything. A panic must not unwind through objc frames.
func runPooled(fn func()) (recovered any) {
	pool := objc.ID(ClsNSAutoreleasePool).Send(SelAlloc).Send(SelInit)
	defer pool.Send(SelDrain)
	defer func() { recovered = recover() }()
	fn()
	return nil
}

// Do runs fn on the main thread and waits for it. On the main thread it runs
// fn inline. A panic in fn is re-raised in the caller.
func Do(fn func()) {
	if err := do(fn, 0); err != nil {
		panic(err) // unreachable without a timeout
	}
}

// DoTimeout is Do with an upper bound on how long to wait for the main queue
// to pick fn up. On timeout fn is dropped and will not run later.
func DoTimeout(fn func(), timeout time.Duration) error { return do(fn, timeout) }

func do(fn func(), timeout time.Duration) error {
	if IsMainThread() {
		if r := runPooled(fn); r != nil {
			panic(r)
		}
		return nil
	}
	j := &job{fn: fn, done: make(chan any, 1)}
	jobsMu.Lock()
	nextID++
	id := nextID
	jobs[id] = j
	jobsMu.Unlock()

	dispatchAsyncF(mainQueue, id, dispatchTramp)

	var r any
	if timeout <= 0 {
		r = <-j.done
	} else {
		select {
		case r = <-j.done:
		case <-time.After(timeout):
			jobsMu.Lock()
			_, queued := jobs[id]
			delete(jobs, id)
			jobsMu.Unlock()
			if queued {
				return ErrTimeout // never started, and now never will
			}
			r = <-j.done // already running: wait it out
		}
	}
	if r != nil {
		panic(r)
	}
	return nil
}

// Async queues fn on the main thread without waiting. A panic in fn
// crashes the program from another goroutine, as an unrecovered panic would,
// instead of unwinding through AppKit.
func Async(fn func()) {
	j := &job{fn: fn, done: make(chan any, 1)}
	jobsMu.Lock()
	nextID++
	id := nextID
	jobs[id] = j
	jobsMu.Unlock()
	dispatchAsyncF(mainQueue, id, dispatchTramp)
	go func() {
		if r := <-j.done; r != nil {
			panic(r)
		}
	}()
}

// Geometry. CGFloat is float64 on every Mac that runs current macOS.

type Point struct {
	_    structs.HostLayout
	X, Y float64
}

type Size struct {
	_             structs.HostLayout
	Width, Height float64
}

type Rect struct {
	_      structs.HostLayout
	Origin Point
	Size   Size
}

// String returns an autoreleased NSString.
func String(s string) objc.ID {
	return objc.ID(ClsNSString).Send(SelStringWithUTF8String, s)
}

// Data returns an autoreleased NSData holding a copy of b.
func Data(b []byte) objc.ID {
	if len(b) == 0 {
		return objc.ID(ClsNSData).Send(SelDataWithBytesLength, unsafe.Pointer(nil), uint(0))
	}
	return objc.ID(ClsNSData).Send(SelDataWithBytesLength, unsafe.Pointer(&b[0]), uint(len(b)))
}

// PrimaryScreenHeight is the height of the screen holding the menu bar, the
// reference for flipping AppKit's bottom-left coordinates.
func PrimaryScreenHeight() float64 {
	screens := objc.ID(ClsNSScreen).Send(SelScreens)
	first := screens.Send(SelFirstObject)
	if first == 0 {
		return 0
	}
	return objc.Send[Rect](first, SelFrame).Size.Height
}
