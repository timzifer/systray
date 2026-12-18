//go:build darwin

// Package objcbind holds what every generated Objective-C binding table of
// this module shares: the table types tools/objcgen emits, their resolution
// and verification, and helpers for strings, blocks and autorelease pools.
package objcbind

import (
	"fmt"
	"runtime"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

// ClassSlot is a class of a symbols.txt and the variable it resolves into.
type ClassSlot struct {
	Name string
	Ptr  *objc.Class
}

// SelectorSlot is a selector of a symbols.txt and its variable.
type SelectorSlot struct {
	Name string
	Ptr  *objc.SEL
}

// Check is one line of a symbols.txt: Class must answer Sel, as a class
// method when Static is set.
type Check struct {
	Class  *objc.Class
	Sel    *objc.SEL
	Static bool
	Spell  string
}

// Table is a generated binding table.
type Table struct {
	Classes   []ClassSlot
	Selectors []SelectorSlot
	Checks    []Check
}

var (
	probeOnce             sync.Once
	selRespondsTo         objc.SEL
	selInstancesRespondTo objc.SEL
	selUTF8String         objc.SEL
	selAlloc, selInit     objc.SEL
	selDrain              objc.SEL
	clsPool, clsNSString  objc.Class
	selStringWithUTF8     objc.SEL
)

func probes() {
	selRespondsTo = objc.RegisterName("respondsToSelector:")
	selInstancesRespondTo = objc.RegisterName("instancesRespondToSelector:")
	selUTF8String = objc.RegisterName("UTF8String")
	selAlloc = objc.RegisterName("alloc")
	selInit = objc.RegisterName("init")
	selDrain = objc.RegisterName("drain")
	selStringWithUTF8 = objc.RegisterName("stringWithUTF8String:")
	clsPool = objc.GetClass("NSAutoreleasePool")
	clsNSString = objc.GetClass("NSString")
}

// Resolve loads the frameworks (absolute paths), fills every class and
// selector variable of t and verifies every check. what names the table in
// errors.
func (t Table) Resolve(what string, frameworks ...string) error {
	for _, path := range frameworks {
		if _, err := purego.Dlopen(path, purego.RTLD_GLOBAL|purego.RTLD_NOW); err != nil {
			return fmt.Errorf("%s: loading %s: %w", what, path, err)
		}
	}
	probeOnce.Do(probes)

	var missing []string
	for _, c := range t.Classes {
		*c.Ptr = objc.GetClass(c.Name)
		if *c.Ptr == 0 {
			missing = append(missing, "class "+c.Name)
		}
	}
	for _, s := range t.Selectors {
		*s.Ptr = objc.RegisterName(s.Name)
	}
	if len(missing) > 0 {
		return fmt.Errorf("%s: missing %v", what, missing)
	}
	for _, c := range t.Checks {
		probe := selInstancesRespondTo
		if c.Static {
			probe = selRespondsTo
		}
		if !objc.Send[bool](objc.ID(*c.Class), probe, *c.Sel) {
			missing = append(missing, c.Spell)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("%s: the system does not answer %v", what, missing)
	}
	return nil
}

// GoString copies an NSString into a Go string. nil gives "".
func GoString(s objc.ID) string {
	if s == 0 {
		return ""
	}
	return objc.Send[string](s, selUTF8String)
}

// NSString returns an autoreleased NSString.
func NSString(s string) objc.ID {
	return objc.ID(clsNSString).Send(selStringWithUTF8, s)
}

// WithPool runs fn inside an autorelease pool on a locked OS thread: a pool
// belongs to the thread it was created on, and a goroutine may move between
// threads at any call.
func WithPool(fn func()) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool := objc.ID(clsPool).Send(selAlloc).Send(selInit)
	defer pool.Send(selDrain)
	fn()
}

// blockLayout is the head of every Objective-C block (Block_layout in
// Apple's Block ABI); invoke takes the block itself as first argument.
type blockLayout struct {
	isa      uintptr
	flags    int32
	reserved int32
	invoke   uintptr
}

// CallBlock invokes a block the system handed us, such as a completion
// handler. purego's Block.Invoke only knows blocks purego created.
func CallBlock(block unsafe.Pointer, args ...uintptr) {
	if block == nil {
		return
	}
	layout := (*blockLayout)(block)
	purego.SyscallN(layout.invoke, append([]uintptr{uintptr(block)}, args...)...)
}
