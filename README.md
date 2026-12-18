# systray

A small system tray package for Go that builds with `CGO_ENABLED=0`, lives
next to other toolkits instead of owning the process, and hands out what the
platforms know beyond a menu: where the icon is, where the click was.

> **Status: concept and macOS spike.** macOS works through
> [purego](https://github.com/ebitengine/purego); Windows and Linux return
> `ErrUnsupported` for now. Nothing is stable. See [docs/concept.md](docs/concept.md).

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
application) skip `Run` and call `systray.New` directly.

Try it: `CGO_ENABLED=0 go run ./examples/minimal`.

## Layout

| Path | What |
|---|---|
| `systray.go`, `menu.go`, `icon.go`, `events.go` | public API, platform independent |
| `tray_darwin.go`, `run_darwin.go` | macOS backend |
| `internal/cocoa` | AppKit bindings: `symbols.txt` → `zsymbols_darwin.go`, main-thread dispatch |
| `tools/objcgen` | generator for `zsymbols_darwin.go` (`go generate ./internal/cocoa`) |
| `examples/minimal` | tray-only example |

## License

BSD 3-Clause, see [LICENSE](LICENSE).
