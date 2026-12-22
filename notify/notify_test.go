package notify

import (
	"errors"
	"runtime"
	"testing"
)

func TestLevelString(t *testing.T) {
	for l, want := range map[Level]string{LevelActive: "active", LevelPassive: "passive", LevelTimeSensitive: "time-sensitive", 9: "Level(9)"} {
		if got := l.String(); got != want {
			t.Errorf("%d.String() = %q, want %q", int(l), got, want)
		}
	}
}

func TestMacOSOption(t *testing.T) {
	var cfg sendConfig
	MacOS(MacOSNote{Level: LevelPassive, Thread: "t"}).apply(&cfg)
	if cfg.macOS == nil || cfg.macOS.Level != LevelPassive || cfg.macOS.Thread != "t" {
		t.Errorf("MacOS option: %+v", cfg.macOS)
	}
}

// TestNewWithoutPlatform: a test binary is no bundle on macOS, and other
// platforms have no backend yet. Both refuse cleanly.
func TestNewWithoutPlatform(t *testing.T) {
	want := ErrUnsupported
	if runtime.GOOS == "darwin" {
		want = ErrNoBundle
	}
	n, err := New(Options{}, Option{}) // a zero Option is ignored
	if !errors.Is(err, want) {
		if n != nil {
			_ = n.Close()
		}
		t.Fatalf("New = %v; want %v", err, want)
	}
}
