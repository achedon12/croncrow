# Croncrow

[Croncrow](https://github.com/achedon12/croncrow) finds the cron jobs and systemd timers that already run on your Linux servers and shows them on one screen: last and next run, failures, missed runs, logs and alerts.

This app runs the Croncrow server. Install the agent on each server to watch from **Settings → Agents**, once Croncrow is reachable over HTTPS through your reverse proxy: agents refuse plain HTTP.

On the first start, open the one-time setup address printed in the app's logs (or the public URL followed by /setup?token= and the setup token, when one is set) to create the admin account.
