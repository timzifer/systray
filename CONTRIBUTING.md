# Contributing

Issues and pull requests are welcome. For a larger change, open an issue
first so we can agree on the API before you write the code.

## Requirements

- The Go version named in [go.mod](go.mod).
- For macOS changes, a Mac with a logged-in session: `TestBind` in
  `internal/cocoa` and `internal/unotify` checks the `symbols.txt` tables
  against the installed frameworks.
- For Windows changes, a Windows machine to try `examples/minimal` by hand.

## Before you open a pull request

CI runs the same checks:

```sh
gofmt -l .                     # prints nothing
go mod tidy -diff              # prints nothing
go generate ./... && git diff --exit-code
go vet ./...
go test -race -count=1 ./...
golangci-lint run              # v2
```

The package must keep building with `CGO_ENABLED=0` for every target,
including those without a backend yet:

```sh
for t in darwin/arm64 darwin/amd64 windows/amd64 windows/arm64 linux/amd64 linux/arm64 freebsd/amd64; do
  CGO_ENABLED=0 GOOS=${t%/*} GOARCH=${t#*/} go vet ./... || break
  CGO_ENABLED=0 GOOS=${t%/*} GOARCH=${t#*/} go build ./... || break
done
```

Tray behaviour (clicks, menus, bounds) is checked by hand with
`examples/minimal`; please say in the pull request on which OS versions you
tried it.

## Conventions

- No cgo, anywhere. macOS goes through purego and
  [go-macapp](https://github.com/timzifer/go-macapp), Windows through
  `x/sys/windows`.
- No `init()` that locks threads or touches the platform.
- Callbacks run on the tray's event goroutine, never on the UI thread. The UI
  thread never waits for user code.
- New Objective-C messages go into the package's `symbols.txt`; run
  `go generate ./...` and commit the generated `zsymbols_darwin.go`.
- New Win32 procedures go into the list in `internal/win32`, which is checked
  before the first call.
- Design decisions are recorded in [docs/concept.md](docs/concept.md).

## Repository layout

| Path | What |
|---|---|
| `systray.go`, `menu.go`, `icon.go` | public API, platform independent |
| `tray_darwin.go`, `layers_darwin.go`, `run_darwin.go` | macOS backend (`layers_darwin.go`: the draw-time image of `IconLayers`) |
| `tray_windows.go` | Windows backend (own UI thread, `Shell_NotifyIcon` version 4) |
| `tray_sni.go` | Linux and BSD backend (StatusNotifierItem) |
| `tray_other.go`, `run_other.go` | placeholder for platforms without a backend |
| `internal/cocoa` | status item bindings: `symbols.txt` → `zsymbols_darwin.go` (go-objc's `cmd/objcgen`, `go generate ./...`); the CoreGraphics functions `IconLayers` draws with (`cg_darwin.go`) |
| `internal/win32` | Win32 procedures (checked at startup), structures, icon and bitmap creation |
| `internal/pixels` | image scaling and BGRA/ARGB conversion for native icons |
| `internal/dbusmenu` | com.canonical.dbusmenu server for the SNI menu |
| `internal/dbustest` | minimal in-process D-Bus bus for the SNI tests |
| `internal/eventq` | the per-tray queue that runs callbacks in order |
| `notify` | notifications (macOS: `UNUserNotificationCenter`, needs an app bundle) |
| `internal/unotify` | UserNotifications bindings, same scheme as `internal/cocoa` |
| `examples/minimal` | tray-only example |
| `examples/notify` | tray whose menu sends notifications |
