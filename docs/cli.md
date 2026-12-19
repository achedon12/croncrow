# Command-line client

`croncrow` is also a command-line client of the API: list jobs and their runs,
read a run's output, acknowledge an incident, keep the server's
configuration in a file ([configuration as code](./config-as-code.md)), and
import push checks from Healthchecks.io or Cronitor ([importers](./importers.md)). It
uses an [API token](./api.md#api-tokens), so it works from a laptop, a CI job
or a script, without a session.

```bash
croncrow jobs --status failing
croncrow runs db-1/backup
croncrow logs 4182 --follow
croncrow ack 37 --note "disk replaced"
croncrow config diff croncrow.yml
```

## Installing

- **In the Docker image**: the server binary is the client too. Inside the
  container it talks to the server itself:
  `docker exec croncrow croncrow jobs` (it still needs a token, see below).
- **On another machine**: download the client of your platform from the
  [release](https://github.com/achedon12/croncrow/releases):
  `croncrow-cli-linux-amd64`, `-linux-arm64`, `-darwin-arm64`,
  `-darwin-amd64` or `-windows-amd64.exe`. Each is listed in
  `checksums.txt` and has a signed build provenance attestation:

  ```bash
  sha256sum -c --ignore-missing checksums.txt
  gh attestation verify croncrow-cli-linux-amd64 --repo achedon12/croncrow
  install -m 755 croncrow-cli-linux-amd64 /usr/local/bin/croncrow
  ```

  Or build it: `make cli` (or `go build ./cmd/croncrow-cli`). It has no
  dependency beyond Go's standard library.

## Connecting

The client needs the server's URL and an API token, taken in this order:

1. the `--url` and `--token` flags;
2. the `CRONCROW_URL` and `CRONCROW_TOKEN` environment variables;
3. the file `~/.config/croncrow/cli.yml` (`$XDG_CONFIG_HOME/croncrow/cli.yml`,
   `%AppData%\croncrow\cli.yml` on Windows), or the one `--config` names:

   ```yaml
   url: https://croncrow.example.com
   token: ccro_…
   ```

   The client refuses this file when its group or others can read it:
   `chmod 600 ~/.config/croncrow/cli.yml`.

Inside the server's container, the URL defaults to the server's own address
(from `CRONCROW_ADDR`).

The token is never printed, not even in error messages. Use HTTPS: the client
warns when the URL is plain `http://` to another machine, since the token
would travel in clear (loopback addresses are fine).

Create the token in **Settings → API tokens**. Reading needs nothing more;
some commands need an extra [scope](./security.md#api-token-scopes), which an
admin chooses when creating the token:

| Command | Scope |
|---|---|
| `jobs`, `runs`, `incidents` | `read` (every token) |
| `logs` | `runs:output` |
| `ack` | `incidents:ack` |
| `config export`, `config diff`, `config apply` | `config:write` |
| `import healthchecks`, `import cronitor` | `checks:import` |

## Commands

Every command takes `--help`. Output is a table for people; `--json` (or
`-o json`) prints the API's JSON instead, for scripts. The common flags
(`--url`, `--token`, `--config`, `--json`, `-o`) can come before or after the
command.

| Command | What it does |
|---|---|
| `croncrow jobs [--host H] [--tag T] [--status S]` | Lists jobs: id, host, label, type, schedule, state, last and next runs. `--status` is `ok`, `failing`, `missed`, `running` or `unknown`. |
| `croncrow runs JOB [--limit N]` | The latest runs of a job (20 by default, at most 200). `JOB` is a job id, or `host/label`; when a host has several jobs with that label, `host/key:KEY` (the key is in `croncrow jobs --json`). |
| `croncrow logs RUN [--follow] [--raw] [--max-wait D]` | A run's output. `--follow` (`-f`) waits for a running run to end, printing its output as it comes, for at most `--max-wait` (1h by default); Ctrl-C stops it cleanly. A fully tracked run is followed through its [live output](./live-output.md) stream (0.7.0), line by line; with an older server, or a run whose output only comes at its end, the client asks again every 2 seconds. |
| `croncrow incidents [--status S]` | Incidents: `active` (open or acknowledged, the default), `open`, `acknowledged`, `resolved` or `all`. |
| `croncrow ack INCIDENT [--note TEXT]` | Acknowledges an incident, and adds the note to its timeline. A note is still added to an incident acknowledged already. |
| `croncrow config export` | Writes the configuration as YAML on stdout: `croncrow config export > croncrow.yml`. |
| `croncrow config diff FILE [--prune] [--exit-code]` | Shows what applying `FILE` would change, without changing anything. `-` reads stdin. |
| `croncrow config apply FILE [--prune] [--yes]` | Shows the changes, asks, then applies them, all or nothing. `--yes` (`-y`) does not ask; reading the file from stdin (`-`) requires it. |
| `croncrow import healthchecks --api-key-env VAR\|--api-key-file FILE [--base-url URL] [--team ID] [--apply]` | Lists what importing the checks of a Healthchecks.io project would create, left out and already there; `--apply` creates them, all or nothing. The key is read from the variable or the file, never the command line, and never printed. `--base-url`: a self-hosted instance (`https://`; the token's owner must be a server admin). |
| `croncrow import cronitor FILE [--team ID] [--apply]` | The same from a Cronitor export: the JSON of its monitors API, or `cronitor.yaml`. `-` reads stdin. |

`config diff` prints one line per object (`+` created, `~` updated, `-`
deleted) with the fields an update changes; a secret shows as
`(secret, changed)`, never its value. With `--exit-code` it exits with 5 when
there are changes, to check in CI that a server matches its file.

`import` prints one line per check of the source: what becomes of it
(`create`, `skip` or `exists`), the new check's id once created, its name,
period or schedule, grace period and tags, and why it is left out or what
changed. `--team` is needed when the token's owner can add checks to several
teams. Tokens never see ping URLs: find them on the **Push checks** page.

### Terminal safety

Job labels, incident titles, error messages and the other text the server
sends are printed with their control characters (escape sequences, carriage
returns, other C0 and C1 characters, DEL) shown as `\xNN`, so a crafted label
cannot clear the screen, rewrite a line, set the terminal's title or write to
the clipboard.

A run's output is escaped the same way when `logs` writes to a terminal. Into
a pipe or a file it is written as it is, byte for byte
(`croncrow logs 4182 > run.log`). `--raw` prints the exact bytes on a terminal
too, for output you trust (colours, progress bars).

## Exit codes

| Code | Meaning |
|---|---|
| 0 | Success. |
| 1 | An error: the server refused the request (a `400` or `409`, a file with problems), could not be reached, or `logs --follow` reached `--max-wait`. |
| 2 | Wrong usage: unknown command or flag, bad argument, no URL or token, a configuration file others can read. |
| 3 | The token was refused: wrong or revoked (`401`), or it lacks the scope (`403`). |
| 4 | Not found (`404`): no such job, run or incident. |
| 5 | `config diff --exit-code`: the file differs from the server. |
| 130 | Interrupted (Ctrl-C). |

## In CI

```yaml
# Fails the job when the server drifted from the file in git.
- run: croncrow config diff --exit-code croncrow.yml
  env:
    CRONCROW_URL: https://croncrow.example.com
    CRONCROW_TOKEN: ${{ secrets.CRONCROW_TOKEN }}
```
