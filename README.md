# systray

A small system tray package for Go that builds with `CGO_ENABLED=0`, lives
next to other toolkits instead of owning the process, and hands out what the
platforms know beyond a menu: where the icon is, where the click was.

> **Status: early.** The tray works on macOS (through
> [purego](https://github.com/ebitengine/purego) and
> [appkit](https://github.com/timzifer/appkit)), Windows (`x/sys/windows`) and
> Linux and the BSDs (StatusNotifierItem over D-Bus with
> [godbus](https://github.com/godbus/dbus)); notifications on macOS. Nothing is
> stable. See [docs/concept.md](docs/concept.md).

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

Programs that already run a UI loop (Fyne, a gomium host, any Cocoa
application) skip `Run` and call `systray.New` directly. On macOS the loop
belongs to [appkit](https://github.com/timzifer/appkit), which creates `NSApp`
and decides who drives the main thread, so systray, gomium and other libraries
in one process share a single loop instead of competing for it.

Try it: `CGO_ENABLED=0 go run ./examples/minimal`.

## Notifications

```go
n, err := notify.New(notify.Options{OnClick: func(id string) { ... }})
// macOS: notify.ErrNoBundle unless the process runs from an .app
err = n.Authorize(ctx)          // asks once
id, err := n.Send(ctx, notify.Notification{Title: "Done", Body: "Build finished"})
```

macOS only delivers notifications to application bundles. For development,
`tools/bundle` wraps a binary (see `examples/notify/main.go`).

## Layout

| Path | What |
|---|---|
| `systray.go`, `menu.go`, `icon.go`, `events.go` | public API, platform independent |
| `tray_darwin.go`, `run_darwin.go` | macOS backend |
| `tray_windows.go` | Windows backend (own UI thread, `Shell_NotifyIcon` version 4) |
| `internal/win32` | Win32 procedures (checked at startup), structures, icon and bitmap creation |
| `internal/pixels` | image scaling and BGRA/ARGB conversion for native icons |
| `tray_sni.go` | Linux/BSD backend (StatusNotifierItem) |
| `internal/dbusmenu` | com.canonical.dbusmenu server for the SNI menu |
| `internal/dbustest` | minimal in-process D-Bus bus for the SNI tests |
| `internal/cocoa` | status item bindings: `symbols.txt` → `zsymbols_darwin.go` (appkit's `cmd/objcgen`, `go generate ./...`) |
| `notify` | notifications (macOS: UNUserNotificationCenter, needs an app bundle) |
| `internal/unotify` | UserNotifications bindings, same scheme as `internal/cocoa` |
| `tools/bundle` | wraps a binary into a minimal `.app` for development |
| `examples/minimal` | tray-only example |
| `examples/notify` | tray whose menu sends notifications |

## License

BSD 3-Clause, see [LICENSE](LICENSE).
