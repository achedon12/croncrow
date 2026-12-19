---
description: Let the Croncrow agent read the periodic jobs of a HashiCorp Nomad cluster and the child jobs they launch, with a read-only ACL token, and flag failed and missed runs.
---

# Nomad periodic jobs

Since 0.9.0 the agent can read the **periodic jobs** of a
[Nomad](https://developer.hashicorp.com/nomad) cluster through its HTTP API,
and turn the child jobs the periodic dispatcher launches into runs. Turn it on
on one agent that can reach Nomad (a Nomad client or server is a good place):
the periodic jobs are reported as jobs of that agent's host, with the type
**Nomad periodic job**, next to the host's own crontabs and timers.

What you get for each periodic job:

- its namespace, job ID and name, its cron spec in plain words, in its time
  zone (`time_zone`, UTC when unset), and its next runs;
- whether it prohibits overlapping runs (`prohibit_overlap`);
- every run: when its first task started and its last one finished, success
  or failure, the first non-zero exit code of its tasks, and the task events
  that tell how it ended;
- alerts when a run fails, or when a scheduled run did not start within the
  grace period. A **stopped** job, or one whose periodic launches are disabled
  (`enabled = false`), is shown as stopped, and no run is expected, nor
  flagged as missed, meanwhile.

The agent only reads: it sends `GET` requests and nothing else (its HTTP
client refuses any other method), never follows a redirect, and needs nothing
more than the `read-job` capability.

## Configuration

Add a `nomad:` section to the agent's configuration
(`/etc/croncrow/agent.yml`, see [the agent](./agent.md#configuration-file)),
then restart it:

```yaml
nomad:
  enabled: true
  address: https://nomad.service.consul:4646
  token_file: /etc/croncrow/nomad-token
  # namespace: batch        # one namespace; all of them by default
  # region: eu-west         # the region of the Nomad agent at address by default
  # ca_file: /etc/croncrow/nomad-ca.pem
  # cert_file: /etc/croncrow/nomad-cli.pem
  # key_file: /etc/croncrow/nomad-cli-key.pem
  # server_name: server.global.nomad
```

| Key | Default | Description |
|---|---|---|
| `nomad.enabled` | `false` | `true` reads the cluster's periodic jobs. |
| `nomad.address` | (required) | The URL of Nomad's HTTP API, `https://host:4646`. `http://` only to this machine (`127.0.0.1`, `::1`, `localhost`), unless `nomad.insecure` is set. |
| `nomad.token_file` | none | Absolute path of a file holding the ACL token (its Secret ID). Leave it out on a cluster without ACLs. |
| `nomad.namespace` | `*` | The namespace to read; `*` reads every namespace the token can see. |
| `nomad.region` | the agent's region | The region to read, sent with every request. |
| `nomad.ca_file` | the system's | Absolute path of the PEM certificates that sign Nomad's certificate (`nomad-agent-ca.pem`). |
| `nomad.cert_file`, `nomad.key_file` | none | A client certificate and its key, for a cluster with `verify_https_client`. Both or none. |
| `nomad.server_name` | the address's host | The name Nomad's certificate is checked against, when it is not the host of `address` (`server.global.nomad`). |
| `nomad.insecure` | `false` | `true` allows a plain `http://` address on another machine. The token then travels in clear text. |

There is no option to skip the certificate check: give the CA instead.

### A read-only token

With ACLs on, give the agent a token of its own, with a policy that can only
read jobs:

```hcl
# croncrow.policy.hcl
namespace "*" {
  capabilities = ["list-jobs", "read-job"]
}
```

```sh
nomad acl policy apply -description "Croncrow agent: read jobs" croncrow croncrow.policy.hcl
nomad acl token create -name croncrow-agent -policy croncrow -type client
sudo install -m 0600 -o root /dev/null /etc/croncrow/nomad-token
echo "<the token's Secret ID>" | sudo tee /etc/croncrow/nomad-token >/dev/null
```

Use `namespace "batch"` instead of `"*"` to limit it to one namespace (and set
`nomad.namespace: batch`). The token is read from its file before each
request, so you can replace it without restarting the agent; it is only sent
to `nomad.address`, in the `X-Nomad-Token` header, and never written to the
agent's logs or errors. Client certificates are read again at each new
connection too.

## How it works

Every interval (60 s by default) the agent lists the jobs (`GET /v1/jobs`, by
pages of 500, with a filter that keeps periodic jobs and child jobs), then
reads the definition of each periodic job (`GET /v1/job/:id`) when it changed
since the last cycle. A child job the dispatcher launched
(`<job>/periodic-<unix time>`) becomes a run: its start once a task of it runs,
its end once it is dead. For that the agent reads its allocations
(`GET /v1/job/:id/allocations`): the run starts when the first task started
and ends when the last one finished; it fails when an allocation failed or was
lost or a task failed, with the first non-zero exit code of a `Terminated`
event (1 when none gives one); its output is the task events that tell how it
ended (`Terminated`, `Killed`, and the events that fail a task), at most 40.
The tasks' logs are not read. At most 50 child jobs have their allocations
read per cycle; the rest wait for the next one. What was already reported is
kept in the agent's state (`nomad-runs.json`), so a restart sends nothing
twice.

Nomad garbage-collects dead child jobs (after `job_gc_threshold`, 4 hours by
default): with the default interval the agent sees every run. A child job
collected while it was running is ended with an unknown outcome. Jobs
dispatched from a parameterized job are not runs of a periodic job and are
left out. Responses are capped at 16 MB and requests time out after 30
seconds; API errors are logged and retried at the next cycle, and the jobs of
the last good list are kept meanwhile, so a short outage of Nomad does not
make them look removed.

### Schedules

The schedule is the job's cron spec as Nomad reads it, shown as it is written:

- 5 fields: as in a crontab (`30 2 * * *`);
- 6 fields: the same with a year last (`30 2 * * * *`);
- 7 fields: seconds first and a year last (`0 30 2 * * * *`);
- `@hourly`, `@daily`, `@weekly`, `@monthly`, `@yearly`.

It is evaluated in the job's `time_zone`, or UTC. Croncrow expects runs, and
flags missed ones, for every spec whose year is `*`. A spec limited to some
years, one using `L`, `W` or `#`, or a job with several specs (`crons`) is
shown as it is, but no run is expected of it, so it is never flagged as
missed by mistake; failed runs are still alerted.

A job with `prohibit_overlap` set skips a launch while its previous run is
still going: Croncrow then flags the skipped launch as missed, which is what
happened. Give such a job a longer grace period if its runs often take longer
than its interval.

## What to know

- Enable it on **one** agent per cluster (or per region): two agents reading
  the same cluster report the same jobs twice, under two hosts.
- The jobs belong to the agent's host: its team, tags and silences apply to
  them, and they go offline with it.
- Full tracking and run now do not apply: Nomad already gives the outcome of
  every run, and the agent never writes to Nomad.
- A server older than 0.9.0 leaves Nomad jobs out (it does not know the type)
  and ignores their runs: upgrade the server first. An agent older than 0.9.0
  ignores the `nomad:` section.
