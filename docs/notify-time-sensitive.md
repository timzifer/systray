# Time-sensitive notifications (macOS)

Some notifications need the user right away, such as an approval that
expires after 30 seconds. While a Focus is on, macOS sends ordinary
notifications straight to Notification Center without a banner. The user
never sees the request and it times out.

```go
n.Send(ctx, notify.Notification{
    Title: "SSH signature",
    Body:  "git@example.com wants to sign · click to approve",
    Level: notify.LevelTimeSensitive,
})
```

`Level` maps to `UNMutableNotificationContent.interruptionLevel` (macOS 12+;
Go 1.26 needs macOS 12 anyway, so it is always there):

| `notify.Level`       | `UNNotificationInterruptionLevel` | Effect |
|----------------------|-----------------------------------|--------|
| `LevelPassive`       | `.passive`                        | list only: no banner, sound or lit screen |
| `LevelActive` (zero) | `.active`                         | banner and sound, held back during a Focus |
| `LevelTimeSensitive` | `.timeSensitive`                  | also breaks through a Focus and stays on screen longer |
| —                    | `.critical`                       | not offered: Apple grants its entitlement only on request |

`RelevanceScore` (0 to 1) maps to `relevanceScore`. It ranks this
application's notifications in the notification summary.

## What time sensitive needs

1. **The entitlement** `com.apple.developer.usernotifications.time-sensitive`
   in the application's code signature.
2. **A provisioning profile** that allows it. The entitlement is restricted:
   AMFI kills a process at launch when its signature claims the entitlement
   but no profile allows it.
3. **The user's consent**, which is on by default. Each Focus has its own
   switch (System Settings → Focus → *the Focus* → Apps → Time Sensitive
   Notifications), and so does each application (System Settings →
   Notifications → *the application* → Time Sensitive Notifications).

Without the entitlement, `Send` still works and returns no error. macOS
delivers the notification as active, so during a Focus it stays hidden. An
application can always send `LevelTimeSensitive`: it gets the higher level
once it is signed properly.

### Tested: ad hoc signature

Tested on macOS 27.0 (26A428) with `examples/notify`. The bundle was made by
`appkit/cmd/bundle` and then signed again with only this entitlement:

```sh
codesign --force --sign - --entitlements ts.entitlements ~/Applications/NotifyDemo.app
~/Applications/NotifyDemo.app/Contents/MacOS/notify-demo   # killed at once: exit 137 (SIGKILL)
```

Signed ad hoc without the entitlement, the same bundle starts normally.
So development bundles from `appkit/cmd/bundle` must not carry the
entitlement. A self-signed certificate was not tested. It has no profile
either, so the same refusal is expected.

### Shipping with it

- An Apple Developer Program team, and an App ID with the *Time Sensitive
  Notifications* capability.
- A provisioning profile for that App ID (Developer ID for distribution
  outside the App Store), embedded as `Contents/embedded.provisionprofile`.
- Sign with the team's certificate and the entitlements file, and use the
  hardened runtime for notarization:

  ```sh
  codesign --force --options runtime --sign "Developer ID Application: …" \
      --entitlements app.entitlements MyApp.app
  ```

The entitlements file:

```xml
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>com.apple.developer.usernotifications.time-sensitive</key>
	<true/>
</dict>
</plist>
```

## Without a profile

Tell users to let the application through each Focus they use: System
Settings → Focus → *the Focus* → Allowed Apps.
