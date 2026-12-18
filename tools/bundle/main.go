// Command bundle wraps an executable into a minimal macOS application bundle,
// enough for APIs that want a bundle identifier, such as notifications:
//
//	go build -o build/notify-demo ./examples/notify
//	go run ./tools/bundle -id dev.example.notify -o ~/Applications/NotifyDemo.app build/notify-demo
//	~/Applications/NotifyDemo.app/Contents/MacOS/notify-demo   # stdout stays in the terminal
//
// The bundle is an agent (LSUIElement): no Dock icon, as befits a tray
// application. On macOS the bundle is signed ad hoc (codesign -s -) so the
// signature covers Info.plist, and registered with LaunchServices
// (lsregister -f) so system services such as notifications know it; elsewhere
// both are skipped. Keep bundles out of /tmp: macOS may refuse to register
// applications there.
// This is a development aid, not a packaging tool: no icons, no entitlements,
// no notarization.
package main

import (
	"bytes"
	"encoding/xml"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
)

var bundleIDRe = regexp.MustCompile(`^[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)+$`)

func main() {
	id := flag.String("id", "", "bundle identifier, e.g. dev.example.tray (required)")
	out := flag.String("o", "", "output path of the .app (required)")
	name := flag.String("name", "", "display name (default: the .app's base name)")
	version := flag.String("version", "0.0.0", "CFBundleShortVersionString")
	sign := flag.Bool("sign", runtime.GOOS == "darwin", "sign ad hoc with codesign")
	register := flag.Bool("register", runtime.GOOS == "darwin", "register the bundle with LaunchServices (lsregister)")
	flag.Usage = func() {
		_, _ = fmt.Fprintln(flag.CommandLine.Output(), "usage: bundle -id ID -o Name.app [flags] EXECUTABLE")
		flag.PrintDefaults()
	}
	flag.Parse()
	if *id == "" || *out == "" || flag.NArg() != 1 {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(*id, *out, *name, *version, *sign, *register, flag.Arg(0)); err != nil {
		fmt.Fprintln(os.Stderr, "bundle:", err)
		os.Exit(1)
	}
}

func run(id, out, name, version string, sign, register bool, exe string) error {
	if !bundleIDRe.MatchString(id) {
		return fmt.Errorf("bundle identifier %q: want reverse-DNS letters, digits and hyphens, like dev.example.tray", id)
	}
	if !strings.HasSuffix(out, ".app") {
		return fmt.Errorf("output %q must end in .app", out)
	}
	if name == "" {
		name = strings.TrimSuffix(filepath.Base(out), ".app")
	}
	exeName := filepath.Base(exe)

	// Start from scratch: leftovers of an earlier build would break the
	// signature.
	if err := os.RemoveAll(out); err != nil {
		return err
	}
	macOS := filepath.Join(out, "Contents", "MacOS")
	if err := os.MkdirAll(macOS, 0o755); err != nil {
		return err
	}
	if err := copyFile(exe, filepath.Join(macOS, exeName), 0o755); err != nil {
		return err
	}
	plist, err := infoPlist(map[string]any{
		"CFBundleIdentifier":            id,
		"CFBundleName":                  name,
		"CFBundleDisplayName":           name,
		"CFBundleExecutable":            exeName,
		"CFBundlePackageType":           "APPL",
		"CFBundleInfoDictionaryVersion": "6.0",
		"CFBundleShortVersionString":    version,
		"CFBundleVersion":               version,
		"LSUIElement":                   true,
		"NSHighResolutionCapable":       true,
	})
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(out, "Contents", "Info.plist"), plist, 0o644); err != nil {
		return err
	}

	if temporary(out) {
		fmt.Fprintln(os.Stderr, "bundle: warning:", out, "is in a temporary folder; macOS services (notifications) may refuse to register it - prefer ~/Applications")
	}
	if sign {
		if err := runTool("codesign", "--force", "--sign", "-", out); err != nil {
			return err
		}
	} else {
		fmt.Fprintln(os.Stderr, "bundle: not signed; on macOS run: codesign --force -s -", out)
	}
	if register {
		abs, err := filepath.Abs(out)
		if err != nil {
			return err
		}
		// Services such as usernoted look applications up in LaunchServices;
		// a bundle that was never opened through Finder or open(1) is unknown.
		if err := runTool(lsregister, "-f", abs); err != nil {
			return err
		}
	}
	return nil
}

const lsregister = "/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister"

func runTool(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s: %w", filepath.Base(name), err)
	}
	return nil
}

// temporary reports whether path lies in a temporary folder (/tmp, the
// per-user $TMPDIR under /var/folders), symlinks resolved.
func temporary(path string) bool {
	abs, err := filepath.Abs(path)
	if err != nil {
		return false
	}
	if dir, err := filepath.EvalSymlinks(filepath.Dir(abs)); err == nil {
		abs = filepath.Join(dir, filepath.Base(abs))
	}
	for _, prefix := range []string{"/tmp/", "/private/tmp/", "/var/folders/", "/private/var/folders/"} {
		if strings.HasPrefix(abs, prefix) {
			return true
		}
	}
	return false
}

func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	if fi, err := in.Stat(); err != nil {
		return err
	} else if !fi.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", src)
	}
	o, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(o, in); err != nil {
		_ = o.Close()
		return err
	}
	return o.Close()
}

// infoPlist renders a flat dictionary of strings and booleans as an XML
// property list, keys sorted.
func infoPlist(entries map[string]any) ([]byte, error) {
	keys := make([]string, 0, len(entries))
	for k := range entries {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	var b bytes.Buffer
	b.WriteString(xml.Header)
	b.WriteString(`<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">` + "\n")
	b.WriteString("<plist version=\"1.0\">\n<dict>\n")
	for _, k := range keys {
		b.WriteString("\t<key>")
		if err := xml.EscapeText(&b, []byte(k)); err != nil {
			return nil, err
		}
		b.WriteString("</key>\n")
		switch v := entries[k].(type) {
		case string:
			b.WriteString("\t<string>")
			if err := xml.EscapeText(&b, []byte(v)); err != nil {
				return nil, err
			}
			b.WriteString("</string>\n")
		case bool:
			if v {
				b.WriteString("\t<true/>\n")
			} else {
				b.WriteString("\t<false/>\n")
			}
		default:
			return nil, errors.New("plist: unsupported value for " + k)
		}
	}
	b.WriteString("</dict>\n</plist>\n")
	return b.Bytes(), nil
}
