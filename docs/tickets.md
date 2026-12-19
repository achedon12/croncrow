---
description: Croncrow opens an issue in GitHub Issues, GitLab Issues or Jira (Cloud, Server and Data Center) when a job's incident opens, comments on it while the incident lasts and closes it when the incident is resolved.
---

# Automatic tickets

Since 0.9.0, a channel can open a ticket in **GitHub Issues**, **GitLab
Issues** or **Jira** (Cloud, Server and Data Center) for each
[incident](./incidents.md) of a job, comment on it while the incident lasts,
and close it when the incident is resolved. Like the
[PagerDuty and Opsgenie](./alerts.md#pagerduty-and-opsgenie) channels, ticket
channels follow incidents rather than every alert.

Add one in **Notifications → Channels → Add channel** and pick **GitHub
Issues**, **GitLab Issues** or **Jira** as the type. Everything a channel
offers applies: the events it takes (*failure*, *missed*), its team, its tag
filters. To open tickets only for the incidents nobody acknowledged in time,
subscribe the channel to no event and make it the target of an
[escalation rule](./incidents.md#escalation): the escalation opens the ticket.

## What happens

- **The incident opens**: the first failure or missed run that reaches the
  channel opens one issue. Its title is the alert's (`[Croncrow] backup failed
  on db-1`), its body gives the job, the host, the schedule, when the problem
  was detected, the run's status and exit code, the alert's text, links to
  the incident, the job and its runbook (with a [public URL](./configuration.md)),
  and the line `Croncrow incident key: croncrow-incident-<id>`. Never the
  command line (like every notification), and never an acknowledgement link:
  issues are often read by more people than your team.
- **The incident goes on**: each failure, missed run or escalation of the
  same incident adds a comment instead of a new issue, 10 minutes apart at
  least and 20 comments at most per issue; a comment says where the incident
  stands (failed runs and missed ones since it opened), so the ones left out
  lose nothing. Muted and silenced jobs add none.
- **The incident is resolved** (the job ran fine again, or someone resolved
  it in Croncrow): Croncrow comments that it is resolved and closes the
  issue, or only comments if you choose **Comment only**. The channel gets
  the resolution even when it does not take *recovered* events; a channel
  disabled since then is left alone.
- **The job fails again later**: that is a new incident, so a new issue.

Offline hosts, disk space, durations, chains, reliability objectives, the
digest and the other events are not sent: use another channel for them.

The incident's page lists its tickets (**Tickets**: the issue's key, a link
to it and its state) to everyone who sees the incident. `GET
/api/incidents/{id}` returns them in `tickets`.

### Output of the failed run

Off by default. With **Output of the failed run** set to *Included in the
issue*, the issue also gets the last 30 lines of the failed run's output
(3000 characters at most), with the values that look like secrets masked
(`PASSWORD=…`, bearer tokens, `--token …`, credentials in URLs). That masking
is a best effort: only include the output when the repository or project is
private to people who may read it.

### One ticket per incident, whatever happens

Croncrow writes down that it is creating the ticket of an incident before it
asks the tracker, so two deliveries at the same time (a failure and an
escalation), a retry or a restart never open a second one:

- A creation the tracker **refuses** (a `4xx`: wrong token, unknown label or
  issue type) is tried again by the next event of the incident.
- A creation whose **answer was lost** (a timeout, a `5xx`, the server
  stopping in the middle) may have gone through: before trying again,
  Croncrow looks the issue up by its `croncrow-incident-<id>` line and adopts
  it when it finds it. GitHub's and Jira's search index can take a little
  while; in the rare case the issue is not indexed yet, a second one can be
  opened.
- A ticket keeps the repository or project it was opened in: a channel
  pointed elsewhere since then no longer comments on it or closes it.
- Deleting the channel forgets its tickets (the issues stay in the tracker).

The **Send test** button opens an issue titled `[Croncrow test] Test
ticket: you can delete it` and closes it at once. If it cannot close it,
the error names the issue.

## GitHub Issues

| Setting | |
|---|---|
| **Repository** | `owner/name`. |
| **Access token** | A **fine-grained personal access token** (*Settings → Developer settings → Fine-grained tokens*) with access to **this repository only** and the permission **Issues: Read and write** (Metadata: read-only comes with it). A classic token with the `repo` scope (or `public_repo` for a public repository) works too, but reaches much more. |
| **GitHub API** | Empty for github.com (`https://api.github.com`). For GitHub Enterprise Server, its API: `https://github.example.com/api/v3`. |
| **Labels** | Optional, separated by commas, 10 at most. GitHub creates the labels that do not exist yet. |

Requests: `POST /repos/{owner}/{repo}/issues`, `POST …/issues/{number}/comments`,
`PATCH …/issues/{number}` (`state: closed`, `state_reason: completed`), and
`GET /search/issues` to find an issue whose creation's answer was lost.

## GitLab Issues

| Setting | |
|---|---|
| **GitLab address** | Empty for gitlab.com, or your GitLab: `https://gitlab.example.com`. |
| **Project** | Its path (`group/subgroup/name`) or its numeric id. |
| **Access token** | A **project access token** with the **Reporter** role (or higher) and the **`api`** scope (*Project → Settings → Access tokens*), or the personal access token of an account that is a Reporter of the project. `read_api` is not enough to write. |
| **Labels** | Optional, separated by commas, 10 at most. |

Requests (REST API v4, the token in `PRIVATE-TOKEN`): `POST /projects/{id}/issues`,
`POST …/issues/{iid}/notes`, `PUT …/issues/{iid}` (`state_event: close`), and
`GET …/issues?search=` to find an issue whose creation's answer was lost.

## Jira

| Setting | |
|---|---|
| **Jira address** | `https://<site>.atlassian.net` on Jira Cloud, or your Jira Server or Data Center's base URL. |
| **Jira deployment** | **Jira Cloud** (REST API v3, the description in the Atlassian Document Format) or **Jira Server or Data Center** (REST API v2, the description in wiki markup, escaped). |
| **Account email** and **Access token** | Jira Cloud: an **API token** (*id.atlassian.com → Security → API tokens*) and the email of its account, sent with basic authentication. Server and Data Center (8.14 or later): a **personal access token** (*Profile → Personal Access Tokens*), sent as a bearer token. The account needs, in the project, the permissions *Browse projects*, *Create issues*, *Add comments* and *Transition issues*. |
| **Project key** | `OPS`. |
| **Issue type** | Optional, `Task` by default. It must exist in the project. |
| **Priority** | Optional: a priority's name for every issue (`High`), or one per kind of event: `failure=High, missed=Medium, escalated=Highest` (an issue opened by an escalation takes the `escalated` one). Empty: the project's default. |
| **Closing transition** | Optional: the name or id of the transition that closes an issue. Empty: the first transition available that leads to a status of the **Done** category. If the issue has none when its incident is resolved, the delivery fails with a message that says so. |
| **Labels** | Optional, separated by commas, 10 at most, without spaces (Jira's rule). |

Requests: `POST /rest/api/{3|2}/issue`, `POST …/issue/{key}/comment`, `GET` then
`POST …/issue/{key}/transitions`, and a JQL search (`/rest/api/3/search/jql`
on Cloud, `/rest/api/2/search` on Server) to find an issue whose creation's
answer was lost.

## Security

- **The token is a secret**: it is returned masked (`••••`) by the API, never
  logged, written in the audit log or put in an error message, and
  [exported as a reference](./config-as-code.md#secrets)
  (`${CRONCROW_CFG_<CHANNEL>_TOKEN}`). Like the other channels' secrets, it
  is kept in the database as it is, not encrypted. Only server
  administrators manage channels; other accounts see them masked.
- **The token only goes where it was saved for**: it is kept when you edit
  the channel without retyping it only if the address keeps the same scheme,
  host, port and path. Changing any of them (`https` to `http`, another
  port, `/api/v3` added, github.com to an Enterprise Server) asks for the
  token again (`400`). The repository or project may change: the token's own
  permissions decide what it reaches.
- **https only**, the name resolved and checked at each connection,
  redirects never followed (a `3xx` is a failed delivery), 15 seconds per
  request and 1 MB of answer at most. Ticket channels are stricter than
  the other channels: they only reach **public addresses**, unless the
  server allows a self-hosted tracker on a private network with
  `CRONCROW_GITHUB_ALLOW_PRIVATE` (GitHub Enterprise Server),
  `CRONCROW_GITLAB_ALLOW_PRIVATE` (GitLab) or `CRONCROW_JIRA_ALLOW_PRIVATE`
  (Jira Server and Data Center). Loopback, link-local and cloud metadata
  addresses are always refused. `CRONCROW_NOTIFY_*` do not apply to them.
- The issue's link shown on the incident page is only kept when it is an
  `http(s)` URL.

## Limits

| | |
|---|---|
| Title | 200 characters |
| Body | 30000 characters; the alert's text 4000, the output 30 lines and 3000 characters |
| Comments | 20 per issue while the incident lasts, 10 minutes apart; the resolution's comment comes on top |
| Labels | 10, 50 characters each |
| Requests | 15 seconds each, 1 MB of answer read |
| A creation in progress | taken over after 2 minutes without an answer (a restart) |

Nothing here was tried against the real services in Croncrow's tests: they
use fake trackers that answer like the documented APIs (GitHub REST
`2022-11-28`, GitLab REST v4, Jira Cloud REST v3 and Jira Server REST v2).
If a tracker answers differently, the channel's last error says so.
