# systray — concept

A small system tray package for Go that builds without cgo on every platform,
lives alongside other toolkits instead of owning the process, and exposes what
the platforms offer beyond a menu: click positions, the icon's bounds, scroll,
an attention state.

Status: the macOS, Windows, Linux and BSD backends and macOS notifications are
done.
This document records the design and what is still open. Nothing is stable
before v1.

## Why another tray package

[`fyne.io/systray`](https://github.com/fyne-io/systray) (the current fork of
[getlantern/systray](https://github.com/getlantern/systray)) works, but:

- **cgo on macOS.** Linux (D-Bus, `godbus`) and Windows (`x/sys/windows`) are
  pure Go already; `systray_darwin.go`/`.m` (≈800 lines of Objective-C) are the
  only reason a consumer needs a C toolchain and cannot cross-compile to darwin.
- **One tray per process, global state.** `menuItems`, `tappedLeft`,
  `TrayOpenedCh`, `systrayReady` are package variables.
- **Side effects on import.** `init() { runtime.LockOSThread() }` pins the main
  goroutine for every importer.
- **It wants the process.** With `Run`/`Register` on macOS it becomes the
  `NSApplication` delegate and calls `[NSApp run]`. Hosts that bring their own
  `NSApplication` subclass (CEF via [gomium](https://github.com/timzifer/gomium)
  needs one implementing `CefAppProtocol`) must not let anyone call
  `sharedApplication` before them.
- **Information thrown away.** StatusNotifierItem's `Activate(x, y)` and
  `SecondaryActivate(x, y)` drop the coordinates, `Scroll` is a no-op, there is
  no way to ask where the icon is.
- **Icons through temp files on Windows.** `iconBytesToFilePath` writes every
  icon to `%TEMP%` and loads it with `LoadImageW`.
- **Unbuffered channels per item** (`ClickedCh`) that block the UI thread when
  nobody reads them.

## Goals

1. `CGO_ENABLED=0` builds for darwin, windows, linux, the BSDs.
2. Instances, not globals: `systray.New` returns a `*Tray`; several per process.
3. No `init` side effects, no event loop unless asked for one (`Run`).
4. Never touch the application delegate, never call `sharedApplication`:
   on macOS `NSApp`, its delegate and the loop belong to
   [go-macapp](https://github.com/timzifer/go-macapp), which `Run` delegates to.
5. Callbacks run on a goroutine owned by the tray, never on the UI thread;
   a slow handler cannot freeze the menu bar.
6. Extras: click position and icon bounds (to anchor a popover/window next to
   the icon), scroll events, attention state, icons from `image.Image`,
   menu-will-open hook, light/dark aware icons, notifications (separate package).
7. A drop-in for existing `fyne.io/systray` users in its own module
   (`compatibility/fyne`).

Non-goals: a widget toolkit, popover windows themselves (we hand out the
geometry; the host draws), mobile.

## Threads

Only macOS needs *the* main thread:

| Platform | Requirement | Reason |
|---|---|---|
| macOS | process main thread (thread 0) | AppKit is main-thread-only; status items, menus and their events live on the main run loop |
| Windows | one fixed OS thread, any | the notification HWND belongs to the thread that created it; only that thread's `GetMessage` loop sees its messages, `TrackPopupMenu` must run there |
| Linux/BSD | none | D-Bus is a socket |

Consequences:

- **Windows:** the package starts its own goroutine, `LockOSThread`s it,
  creates a message-only window and runs `GetMessage` there. Invisible to the host.
- **Linux/BSD:** plain goroutines on the session bus connection.
- **macOS:** all AppKit work goes through go-macapp's `mainthread.Do` (the main
  dispatch queue; inline when already on the main thread).
  [go-macapp](https://github.com/timzifer/go-macapp) (split out of this repository,
  [#5](https://github.com/timzifer/systray/issues/5)) is the one place in
  the process that creates `NSApp` and decides who drives the loop.
  Work only makes progress while somebody runs the main run loop:
  - a host does (Fyne, gomium's pump, Wails, a Cocoa app) — nothing to do, `New` just works;
  - nobody does — the program calls `systray.Run(ctx, fn)` from `main` with the
    main goroutine locked (`runtime.LockOSThread()` in `init` of package main).
    `Run` installs `NSApp` through `app.Install` with the accessory activation
    policy and hands over to `mainthread.Run`, which runs `[NSApp run]` and
    calls `fn` on another goroutine. It stops the loop only after `fn`
    returned (ending `ctx` asks `fn` to return): trays closed on the way out
    still need the loop. A second loop owner in the process gets
    `ErrLoopOwned`; a quit request (logout, shutdown) ends `ctx`, and the
    process exits once `fn` has returned.
  - `New` waits a bounded time for the main queue and reports `ErrNoMainLoop`
    instead of hanging forever when neither is the case.

On Windows and Linux `Run` just calls `fn`, so the same `main` works everywhere.

## API

What exists today; `OnScroll` and `SetAttention` are planned (see *Extras*).

```go
tray, err := systray.New(systray.Config{
    Icon:    systray.IconPNG(png).Template(), // Template: macOS only
    Tooltip: "Backup",
    Menu: []systray.MenuItem{
        {Label: "Open", OnClick: open},
        systray.Separator(),
        {Label: "Quit", OnClick: cancel},
    },
    OnClick: func(ev systray.ClickEvent) { showPopoverAt(ev.Bounds) },
    OnMenuOpen: refreshMenu,                  // SetMenu works while open
    // OnScroll: func(ev systray.ScrollEvent) { ... }, // planned
})
defer tray.Close()

tray.SetTitle("3")
tray.SetMenu(newItems)      // whole tree; macOS updates an open menu in place
b, _ := tray.Bounds()       // screen rect of the icon, top-left origin
```

Menus are values, not handles: `SetMenu` takes the full tree. Toggling a
checkbox means calling `SetMenu` again with `Checked` flipped. Platforms diff
against what they show (dbusmenu wants `LayoutUpdated` with revisions; Windows
and macOS can patch items in place). A handle-based layer for fyne
compatibility is built on top in `compatibility/fyne`.

Click semantics:

- `OnClick == nil`: any click opens the menu (platform default).
- `OnClick != nil`: primary click calls it; secondary click calls
  `OnSecondaryClick` if set, otherwise opens the menu.

Coordinates are in the platform's logical units (points on macOS, physical
pixels on Windows for now, whatever the SNI host sends on Linux), with a
top-left origin on the primary screen. `Rect` says which; DPI handling is an
open point below.

## Bindings: the gomium pattern without cgo

gomium binds libcef from a symbol list (`cef_shim_symbols.txt`): a generator
emits tail-jump trampolines, a pointer table and the Go name list; the loader
fills the table with `dlsym` and refuses to start when list and table disagree.

Without cgo there is no `.S` through the C toolchain and no C table, so the
pieces move:

- **Calls Go → C** go through `purego` (`RegisterLibFunc`, `objc.Send`), which
  uses its own assembly trampolines and `//go:cgo_import_dynamic`, the same
  mechanism `x/sys/unix` uses on darwin.
- **Calls C → Go** (target/action, `dispatch_async_f`, menu delegate) need the
  runtime to accept a foreign thread entering Go. Without cgo the runtime
  believes there is none; purego's `fakecgo` supplies that. Rebuilding it would
  mean owning the most runtime-dependent part of purego, so we depend on purego
  (darwin only) and keep our own discipline on top.
- **Our symbol list** is `internal/cocoa/symbols.txt`: one line per
  `Class ±selector` we send that is specific to the status item; menus
  (`macapp/menu`) and images (`macapp/image`) come from go-macapp, with its own
  list. go-objc's `cmd/objcgen` turns it into
  typed `Cls*`/`Sel*` variables plus a check table (`zsymbols_darwin.go`),
  resolved by `go-objc`'s `Table.Resolve`. `cocoa.Bind()` loads
  AppKit, resolves every class and selector, and verifies each pair with
  `respondsToSelector:`/`instancesRespondToSelector:` before the first message
  is sent — the counterpart to gomium's slot-count check. A selector that is
  not in the list does not compile; a selector a future macOS drops fails at
  `New` with its name instead of crashing in `objc_msgSend`.

Windows needs nothing of this (`syscall.NewCallback`, `x/sys/windows`); Linux
needs no FFI at all.

## Platform notes

**macOS** (done). `NSStatusBar systemStatusBar` → `statusItemWithLength:`. One
runtime-registered target class (`TSYTrayTarget`) receives the button's
actions; the instance → `*Tray` mapping is a Go map. The menu is an
`macapp/menu.Menu` whose clicks go through the tray's event queue.
Secondary click with `OnClick` set: assign `statusItem.menu`, `performClick:`,
unassign. Bounds: `button.window.frame`, flipped against the primary screen.
Images: `macapp/image`, height 18pt (16pt in menus), template flag.

**Windows** (done). `Shell_NotifyIconW` with `NOTIFYICON_VERSION_4` (`NIN_SELECT`,
`NIN_KEYSELECT`, `WM_CONTEXTMENU` with coordinates in `wParam`),
`Shell_NotifyIconGetRect` for bounds, `TaskbarCreated` re-registration, icons
from memory (`CreateIconIndirect` with a 32-bit DIB; `internal/pixels` fits the
image to `SM_CXSMICON`), menus through `TrackPopupMenuEx(TPM_RETURNCMD)`. All
trays share one UI thread with a hidden top-level window (message-only windows
miss the `TaskbarCreated` broadcast). The Win32 procedures are one list in
`internal/win32`, resolved and checked before the first call. Open: a GUID per
tray so Windows keeps the user's "always show" choice (Windows binds it to the
executable path). Mouse wheel over the icon is not delivered by the shell;
`OnScroll` stays nil there.

**Linux/BSD** (done; not DragonFly, which godbus does not build for).
StatusNotifierItem plus com.canonical.dbusmenu over godbus, each tray on a
private session bus connection of its own (closing it removes the item; no
shared object paths). The item registers with `org.kde.StatusNotifierWatcher`
and again whenever the watcher's name gets a new owner (panel restart, panel
started after the application); without a watcher `New` still succeeds.
Clicks: `Activate(x, y)` is the primary click; without `OnClick` the item says
`ItemIsMenu` and the host opens the menu itself. The host shows the dbusmenu on
the secondary click; with `OnSecondaryClick` the item has no menu
(`/NO_DBUSMENU`), so the host calls `ContextMenu(x, y)` instead, which matches
"the handler replaces the menu" elsewhere. `SecondaryActivate` (middle click)
and `Scroll` have no event yet. Coordinates are what the host sends (often 0, 0
on Wayland); there are no icon bounds, `Bounds` returns an error. Icons:
`IconPixmap` in ARGB32 network order at 16–64 px. Menu: `internal/dbusmenu`
(ids are new for every layout, `LayoutUpdated` on change, `AboutToShow` and the
`opened` event merged into one `OnMenuOpen`, `closed` gives `OnMenuClose`). Tests run against
`internal/dbustest`, a minimal in-process bus, with a fake watcher as host.
Open: template icons are drawn as they are (black on a dark panel); GNOME
shows SNI only with the AppIndicator extension, which is documented, not fixed.

## Extras, in order

1. Click position and icon bounds (done: macOS, Windows).
2. Menu open/close hooks, `SetMenu` while the menu is open (done: macOS, Windows).
3. Scroll events (Linux; macOS via `scrollWheel:` on the button).
4. Attention state (`SetAttention(bool)`): SNI `NeedsAttention`; macOS swaps
   to an alternate image; Windows swaps the icon.
5. Icons from `image.Image` (done), several sizes, light/dark variants.
   Colored badges on a template icon (done: macOS, [#19](https://github.com/timzifer/systray/issues/19)):
   `IconLayers(template, overlay)`. A template image cannot carry color, and
   the menu bar's appearance is not the system theme (light mode over a dark
   wallpaper gives a dark menu bar), so the icon is tinted at draw time: an
   `NSImage` from `imageWithSize:flipped:drawingHandler:` with
   `NSImageCacheNever`, whose handler clips to the template's alpha
   (`CGContextClipToMask`), fills with `labelColor` as the current drawing
   appearance resolves it, and draws the overlay. Both layers become
   `CGImage`s once per icon; a cleanup releases them when AppKit drops the
   block. Elsewhere, and in menu items, the layers are composed once.
6. Notifications in `systray/notify` (macOS done): a portable facade.
   The macOS implementation lives in
   [`macapp/notify`](https://github.com/timzifer/go-macapp/tree/main/notify)
   (timzifer/appkit#21), because the notification center's delegate is a
   process-wide resource and the bundle and signing requirements live in
   go-macapp already. systray keeps a small common API (title, subtitle,
   body, silent, click) plus platform options: portable option types such
   as `MacOS(MacOSNote{Level, RelevanceScore, Thread})`, ignored on other
   platforms, and darwin-only pass-throughs to go-macapp (`AppKitOptions`,
   `AppKitNote`, `Notifier.AppKit`). Later: Windows (toast via WinRT, or
   the tray's balloon `NIF_INFO`), `org.freedesktop.Notifications`, each
   with its own option type.

## Fyne compatibility

`compatibility/fyne` is a separate module that exposes the `fyne.io/systray`
API (package `systray`, globals, `ClickedCh`, `RunWithExternalLoop`, …) on top
of one default `*Tray`. Fyne's GLFW driver uses only `RunWithExternalLoop`,
`SetIcon`, `SetTemplateIcon`, `SetTitle`, `SetOnTapped`, `ResetMenu`,
`AddMenuItem`, `AddMenuItemCheckbox`, `AddSeparator`, `MenuItem` and
`KeyModifier*`; the rest of the API is for direct users.

Open: Fyne imports `fyne.io/systray` by path, so a Fyne app switches with a
`replace` directive. Whether `go` accepts a replacement whose `go.mod` declares
`github.com/timzifer/systray/compatibility/fyne` or insists on
`module fyne.io/systray` has to be tried with the first prototype.

## Open points

- DPI: report Windows coordinates in physical pixels or logical (per-monitor
  DPI awareness of the host decides what the host can use).
- Menu diffing granularity per platform.
- Keyboard shortcuts in menus (macOS `keyEquivalent`, Windows `\t` text only,
  dbusmenu `shortcut`).
- Whether `Run` needs options (activation policy for a tray app that also
  shows a Dock icon). Until then: `macapp/app.ShowInDock` at run time.

## Testing

CI cross-compiles every `GOOS` with `CGO_ENABLED=0`, runs `go vet` for each
and the unit tests on Linux and macOS; on macOS that includes `TestBind`,
which checks the `symbols.txt` tables against the installed frameworks.
Tray behaviour (clicks, menus, bounds) is checked by hand on macOS and Windows
with `examples/minimal`.
