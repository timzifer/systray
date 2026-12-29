//go:build darwin

package notify

import (
	"testing"

	appnotify "github.com/timzifer/go-macapp/notify"
)

func TestAppKitNote(t *testing.T) {
	note := Notification{ID: "id", Title: "T", Subtitle: "S", Body: "B", Silent: true}
	var cfg sendConfig
	for _, o := range []SendOption{
		MacOS(MacOSNote{Level: LevelTimeSensitive, RelevanceScore: 0.5, Thread: "th"}),
		AppKitNote(func(n *appnotify.Notification) { n.Category = "c" }),
		AppKitNote(func(n *appnotify.Notification) { n.Thread += "2" }), // after MacOS, in order
	} {
		o.apply(&cfg)
	}
	got := appKitNote(note, cfg)
	want := appnotify.Notification{ID: "id", Title: "T", Subtitle: "S", Body: "B", Silent: true,
		Level: appnotify.LevelTimeSensitive, RelevanceScore: 0.5, Thread: "th2", Category: "c"}
	if got != want {
		t.Errorf("appKitNote = %+v\nwant %+v", got, want)
	}
	if l := appKitLevel(Level(7)); l == appnotify.LevelActive || l == appnotify.LevelPassive || l == appnotify.LevelTimeSensitive {
		t.Errorf("unknown level mapped to %v", l)
	}
	if got := appKitNote(Notification{Title: "x"}, sendConfig{}); got.Level != appnotify.LevelActive {
		t.Errorf("default level = %v", got.Level)
	}
}

func TestAppKitOptions(t *testing.T) {
	var cfg newConfig
	AppKitOptions(func(o *appnotify.Options) { o.Categories = []appnotify.Category{{ID: "c"}} }).apply(&cfg)
	ao := appnotify.Options{}
	for _, fn := range cfg.platform.appkit {
		fn(&ao)
	}
	if len(ao.Categories) != 1 {
		t.Errorf("AppKitOptions not applied: %+v", ao)
	}
}
