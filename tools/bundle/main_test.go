package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunWritesBundle(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "demo")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	app := filepath.Join(dir, "Demo.app")
	if err := run("dev.example.demo", app, "", "1.2.3", false, false, exe); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(filepath.Join(app, "Contents", "MacOS", "demo")); err != nil || fi.Mode()&0o111 == 0 {
		t.Fatalf("executable missing or not executable: %v", err)
	}
	plist, err := os.ReadFile(filepath.Join(app, "Contents", "Info.plist"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"<key>CFBundleIdentifier</key>\n\t<string>dev.example.demo</string>",
		"<key>CFBundleExecutable</key>\n\t<string>demo</string>",
		"<key>CFBundleName</key>\n\t<string>Demo</string>",
		"<key>LSUIElement</key>\n\t<true/>",
	} {
		if !strings.Contains(string(plist), want) {
			t.Errorf("Info.plist lacks %q:\n%s", want, plist)
		}
	}
}

func TestRunRejectsBadInput(t *testing.T) {
	dir := t.TempDir()
	for _, c := range []struct{ id, out string }{
		{"nodots", filepath.Join(dir, "A.app")},
		{"dev.example.a b", filepath.Join(dir, "A.app")},
		{"dev.example.a", filepath.Join(dir, "A")},
	} {
		if err := run(c.id, c.out, "", "0", false, false, "/bin/sh"); err == nil {
			t.Errorf("run(%q, %q) succeeded", c.id, c.out)
		}
	}
}

func TestTemporary(t *testing.T) {
	for path, want := range map[string]bool{
		"/tmp/A.app":                        true,
		"/private/tmp/A.app":                true,
		"/var/folders/xy/T/A.app":           true,
		"/Users/someone/Applications/A.app": false,
		"/Volumes/Development/build/A.app":  false,
	} {
		if got := temporary(path); got != want {
			t.Errorf("temporary(%q) = %v, want %v", path, got, want)
		}
	}
}
