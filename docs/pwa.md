---
description: Install Croncrow as an app on Android, iPhone, iPad and desktop, and get its alerts as push notifications on each device, with no third-party service to set up.
---

# App and push notifications

Croncrow's interface installs as an app on phones, tablets and computers, and
sends alerts as native notifications to the devices where you turn them on.
There is nothing extra to run: the server signs and encrypts the messages
itself and hands them to each browser's own push service (Google's for Chrome
and Android, Mozilla's for Firefox, Apple's for Safari, Microsoft's for Edge on
Windows).

Both need the interface served over **HTTPS** (see [Reverse proxy](./reverse-proxy.md)):
browsers only offer installation and push to secure pages. `http://localhost`
works too, for a try on your own machine.

## Installing the app

The app is the same interface in its own window, with its own icon, starting
on the overview. It keeps working when the server is briefly out of reach: the
interface opens from its cache and shows that it can't load data.

### Android (Chrome, Edge, Samsung Internet)

Open Croncrow, then the browser's menu and **Install app** (or **Add to Home
screen**). Chrome may also offer it in a banner.

### iPhone and iPad (Safari, iOS and iPadOS 16.4 or later)

Open Croncrow in Safari, tap **Share**, then **Add to Home Screen**. On iOS and
iPadOS, **push notifications only reach the installed app**: open Croncrow from
the home screen icon, not from Safari, before turning notifications on.
Other browsers on iOS (Chrome, Firefox) use Safari's engine: add the app from
Safari.

### Desktop (Chrome, Edge, Safari on macOS Sonoma or later)

Chrome and Edge show an install icon at the end of the address bar, or
**Install Croncrow** in their menu. Safari: **File → Add to Dock**. Firefox
does not install web apps, but receives push notifications in its tabs.

## Push notifications

Push notifications go through a **Web push** channel, like any other
[channel](./alerts.md#channels), and to the devices where people turned them
on. Two steps:

1. An admin adds a **Web push** channel under **Notifications**, with the
   events it sends, and its recipients: **everyone who turned notifications
   on**, or **chosen people only** (their accounts, viewers included).
2. Each person, on each device, opens **Settings → Push notifications** and
   clicks **Turn on notifications**, then allows them when the browser asks.
   The device appears in their list, marked **This device**.

**Send a test** on the channel then reaches every device it covers. A
notification shows the alert's title and one line (for example *backup.sh
failed on db-1*, *exit code 2*); tapping it opens the job's page (or the host's,
or the alerts), in the window already open if there is one. A newer
notification about the same job replaces the previous one instead of piling
up.

Each person manages their own devices: turning notifications off or removing a
device stops them there. Admins also see **everyone's devices** in the same
tab, and can remove any of them. An account that is removed loses its devices.
Each account can have 20 devices, and the server 1000.

### The contact sent to push services

Push services want a way to reach whoever sends messages (the `sub` of
[VAPID](https://www.rfc-editor.org/rfc/rfc8292)). Croncrow sends
`CRONCROW_WEBPUSH_SUBJECT` when it is set (a `mailto:` address or an `https://`
URL), else the [public URL](./configuration.md) when it starts with `https://`.
Without either, it sends a placeholder that Chrome and Firefox accept but
**Safari refuses**: set one of them if anyone uses an iPhone, an iPad or Safari
on macOS. The settings tab warns admins when neither is set.

```bash
CRONCROW_WEBPUSH_SUBJECT=mailto:ops@example.com
```

## What a notification contains

The push message holds, encrypted for the one device it is sent to:

```json
{
  "title": "backup.sh failed on db-1",
  "body": "backup.sh failed (exit code 2) at 2026-12-18T03:00:04Z.",
  "url": "/jobs/42",
  "tag": "croncrow-jobs-42",
  "event": "failure"
}
```

That is the alert's title (at most 120 characters) and the first line of its
text (at most 240), the page to open (`/jobs/<id>`, `/hosts/<id>` or `/alerts`,
always a path of the interface itself) and a tag. **Never the run's output, the
command line or anything secret**: alert texts already leave the command out.
The push service only sees encrypted bytes, the time and the urgency (high for
failures and offline hosts, normal otherwise); it keeps a message 24 hours for
a device that is offline.

The keys: on first need, the server makes a key pair (P-256) and keeps it in
its database. The public key goes to browsers when they subscribe; the private
key signs every message and never leaves the server. Each device gets its own
encryption keys from its browser. Restoring a backup of the data folder keeps
the key pair, so devices keep working; a new database means turning
notifications on again on each device.

## What the app caches

The app's service worker caches the interface's static files only: scripts,
styles, fonts, icons and the manifest. It never caches nor even sees the API,
pings, badges, metrics or the install script: everything you see comes from the
server at the moment you look. Each release replaces the cache of the previous
one.

## Troubleshooting

| Symptom | What to check |
|---|---|
| No **Install** option | The page must be served over HTTPS with a valid certificate. On iOS, install from Safari. |
| *This browser can't receive web push notifications* | An old browser, or a private window (Firefox and Safari turn push off there). |
| *Notifications need Croncrow to be served over HTTPS* | Put Croncrow behind a reverse proxy with TLS ([Reverse proxy](./reverse-proxy.md)). |
| *Tap Share, then Add to Home Screen* on an iPhone | Notifications on iOS only work in the installed app: add it to the home screen and open it from there. iOS 16.4 or later. |
| *Notifications are blocked for this site* | You (or a policy) refused them once: allow notifications for the site in the browser's site settings (Android: long-press the app icon, **App info → Notifications**), then reload. |
| The test fails with *no device has turned notifications on* | Nobody covered by the channel has turned them on yet, or the chosen people have no device. |
| The test fails on Safari devices only | Set `CRONCROW_WEBPUSH_SUBJECT` or an `https://` public URL ([above](#the-contact-sent-to-push-services)). |
| A device stopped receiving | Its line under **Settings → Push notifications** shows the last notification and failures. Turn notifications off and on again on that device. A browser that drops its subscription (uninstalled app, cleared site data) is removed on the next message. |
| Nothing arrives, the test says it was sent | The phone's own settings: notifications for the browser or the app, focus or do-not-disturb modes, battery saving. |
| Outbound traffic is filtered | The server must reach the push services over HTTPS: `fcm.googleapis.com`, `updates.push.services.mozilla.com`, `web.push.apple.com`, `*.notify.windows.com`. Push endpoints on private, loopback or link-local addresses are always refused. |
