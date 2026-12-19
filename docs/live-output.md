---
description: Watch the output of a running cron job as it is written, on its page in Croncrow or with croncrow logs --follow.
---

# Live output

A [fully tracked](./agent.md#full-tracking) job's output shows on its page
while it runs, line by line, instead of only once it has ended. Handy for a
long backup, a migration started with [run now](./agent.md#run-now), or a job
that seems stuck. Since 0.7.0.

## On the job's page

When the latest run of a fully tracked job is still going, the job's page
shows a **Live output** panel above the run history:

- the output appears as the job writes it, with its colours, about once a
  second;
- it scrolls to follow the new lines; scroll up to read something and it
  stops following, **Follow** takes you back to the end;
- the status says **Running…**, then **Finished with exit code N** once the
  run is over, with its duration; **View the run** opens the stored run in
  the history;
- if the network drops, it says so and reconnects on its own, carrying on
  where it left off, without repeating lines.

The live view is only a view: the run's output is stored as before, from the
run's result, and that is what the history, notifications, search and
[output assertions](./api.md#output-assertions) use.

Everyone who may read a run's output may watch it live: every signed-in user,
viewers included.

## From the command line

```bash
croncrow logs 4182 --follow
```

prints a fully tracked run's output as it comes, then how it ended (see the
[command-line client](./cli.md)). The API token needs the `runs:output`
scope, as for a finished run's output.

## What is shown, and what is not

- Only **fully tracked** jobs stream their output: their agent runs the
  command and sees its output as it is written. Jobs followed through the
  journal or the cron log (systemd timers, Kubernetes, Windows tasks…) show
  their output once the run has ended, as before.
- The agent must be 0.7.0 or later. An older agent's running job shows the
  panel with *Waiting for the first lines of output…* until it ends.
- A job of a regular user whose results go through the agent's
  [inbox](./security.md) (the user cannot read the agent's API key) reports
  at its end only.
- What the job writes is sent as it is, colours and progress bars included,
  and cleaned like stored output (valid UTF-8, no NUL bytes). It stops at the
  output limit of a run (`CRONCROW_OUTPUT_LIMIT_KB`, 256 KB by default), like
  the stored output; the panel then marks it as truncated, like a stored
  output cut at the limit.
- When the server is slow to take the output, the agent drops what does not
  fit in its small buffer rather than wait: the panel shows
  *[1.2 KB skipped: the server could not keep up]* where it happened. The stored output is complete all
  the same.

## The job is never slowed down

The agent keeps the live output in a buffer of its own (64 KB) and sends it
from the side: writing to it never waits for the network. What the job writes
to its own output, its exit code and its timing are exactly the same with or
without the live view. If the server cannot take the output (three failures
in a row, or a server older than 0.7.0), the agent stops sending it for the
rest of the run.

## Behind a reverse proxy

The live view is a long-lived response (Server-Sent Events). Caddy and
Traefik pass it as it is; nginx too, thanks to the `X-Accel-Buffering: no`
header Croncrow sends. If lines only show up in bursts, a proxy is buffering
the response: see [Reverse proxy → Live output](./reverse-proxy.md#live-output).

## Limits

Live output is kept in the server's memory, never on disk, and dropped when
the run ends. At most 20 runs per host and 200 in all stream at once, and at
most 10 live views per account (20 per run). See the
[API](./api.md#live-output) for the stream itself and the
[security model](./security.md#limits) for every limit.
