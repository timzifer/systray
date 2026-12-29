# systray

<p align="center">
  <img src="docs/images/gopher.png" alt="systray gopher" width="200">
</p>

[![Go Reference](https://pkg.go.dev/badge/github.com/timzifer/systray.svg)](https://pkg.go.dev/github.com/timzifer/systray)
[![CI](https://github.com/timzifer/systray/actions/workflows/ci.yml/badge.svg)](https://github.com/timzifer/systray/actions/workflows/ci.yml)

A small system tray package for Go that builds with `CGO_ENABLED=0`, lives
next to other toolkits instead of owning the process, and hands out what the
platforms know beyond a menu: where the icon is, where the click was.

- **No cgo, on every platform.** macOS goes through
  [purego](https://github.com/ebitengine/purego), Windows through
  `x/sys/windows`, Linux and the BSDs through
  [godbus](https://github.com/godbus/dbus). Cross-compiling to darwin needs no
  C toolchain.
- **Trays are values.** `systray.New` returns a `*Tray`; a process may hold
  several. No package globals, no `init()` side effects.
- **Plays along with other toolkits.** It never takes over the process. On
  macOS the one `NSApp` and its run loop belong to
  [go-macapp](https://github.com/timzifer/go-macapp), which systray shares with
  Fyne, [gomium](https://github.com/timzifer/gomium) or any Cocoa host.
- **Callbacks off the UI thread.** Handlers run one at a time on a goroutine
  of the tray's, so a slow handler cannot freeze the menu bar.
- **More than a menu.** Click position, icon bounds (to anchor a popover next
  to the icon), menu open/close hooks, and menus you can update while they are
  open.

> **Status: early.** The API may change until v1.

| Platform | |
|---|---|
| macOS | ✅ `NSStatusItem` |
| Windows | ✅ `Shell_NotifyIcon` (version 4) |
| Linux, BSD | ✅ StatusNotifierItem over D-Bus (GNOME needs the AppIndicator extension; not DragonFly) |

Unsupported platforms build fine and return `ErrUnsupported` from `New`.

## Install

```sh
go get github.com/timzifer/systray
```

Requires the Go version named in [go.mod](go.mod).

## Quick start

```go
func init() { runtime.LockOSThread() } // macOS: Run needs the main thread

func main() {
    ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
    defer stop()
    err := systray.Run(ctx, func(ctx context.Context) error {
        tray, err := systray.New(systray.Config{
            Icon:    systray.IconPNG(iconPNG).Template(),
            Tooltip: "Hello",
            Menu: []systray.MenuItem{
                {Label: "Quit", OnClick: stop},
            },
            OnClick: func(ev systray.ClickEvent) {
                fmt.Println("icon at", ev.Bounds)
            },
        })
        if err != nil {
            return err
        }
        defer tray.Close()
        <-ctx.Done()
        return nil
    })
    if err != nil {
        log.Fatal(err)
    }
}
```

Try it:

```sh
CGO_ENABLED=0 go run ./examples/minimal
```

### Inside another toolkit

Programs that already run a UI loop (Fyne, a gomium host, any Cocoa
application) skip `Run` and call `systray.New` directly. On macOS the loop
belongs to go-macapp, which creates `NSApp` and decides who drives the main
thread, so systray, gomium and other libraries in one process share a single
loop instead of competing for it. When nobody runs the loop, `New` returns
`ErrNoMainLoop` instead of hanging.

## Icons

`IconPNG` and `IconImage` make an icon; `Template()` lets the macOS menu bar
tint it. For a colored badge on a monochrome icon (a status dot, a progress
ring) use `IconLayers`: the template layer is tinted like a template image,
the overlay is drawn as it is.

```go
icon, err := systray.IconLayers(keyShape, blueDot) // same size; leave a margin around the dot transparent
_ = tray.SetIcon(icon)
```

On macOS the tint is chosen each time the menu bar draws the icon, so it
follows light, dark and a dark menu bar over a dark wallpaper without any
appearance detection. On other platforms, and in menu items, the two layers
are composed once.

## Menus

Menus are values, not handles: build the tree and pass it in. To flip a check
mark or rename an entry, call `SetMenu` with the new tree.

```go
tray.SetMenu([]systray.MenuItem{
    {Label: "Pause sync", Checked: paused, OnClick: togglePause},
    {Label: "Recent", Submenu: recent},
    systray.Separator(),
    {Label: "Quit", OnClick: stop},
})
```

`SetMenu` may be called while the menu is open, for example from
`Config.OnMenuOpen`. On macOS a menu with the same structure updates in place;
otherwise the new menu takes over once the open one has closed.

## Clicks and bounds

With `Config.OnClick` set, the primary click goes to your handler and the
secondary click opens the menu (or goes to `OnSecondaryClick`). Each
`ClickEvent` carries the pointer position and the icon's rectangle, with a
top-left origin on the primary screen, so you can place a window right under
the icon. `Tray.Bounds` asks for the rectangle at any time.

## Notifications

systray shows the icon; notifications are the business of
[keryx](https://github.com/timzifer/keryx), which goes well with it. Up to
v0.8.0 it was the package `notify` here: to move, change the import path and
`notify.` to `keryx.`.

## Background jobs (macOS)

A tray that shows the state of a job (a backup, a sync) should not run the
job itself: the job has to run while the tray is not running. Ship it as a
LaunchAgent inside the `.app` and let the tray register it with
[`macapp/login`](https://github.com/timzifer/go-macapp/tree/main/login):

```go
agent := login.Agent("dev.example.backup.agent.plist") // Contents/Library/LaunchAgents
if err := agent.Register(); errors.Is(err, login.ErrNotFound) { ... }
if st, _ := agent.Status(); st == login.RequiresApproval {
    login.OpenSystemSettingsLoginItems()
}
```

For development, [`macapp/cmd/bundle`](https://github.com/timzifer/go-macapp/tree/main/cmd/bundle) `-agent PLIST` copies the plist into the
bundle and checks that its `BundleProgram` names an executable passed after
the main one.

## Documentation

- API reference: [pkg.go.dev/github.com/timzifer/systray](https://pkg.go.dev/github.com/timzifer/systray)
- Design and platform notes: [docs/concept.md](docs/concept.md)
- Contributing and repository layout: [CONTRIBUTING.md](CONTRIBUTING.md)
- Reporting security issues: [SECURITY.md](SECURITY.md)

## License

[MIT](LICENSE)
