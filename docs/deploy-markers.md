---
description: Deployment markers in Croncrow, recorded by your CI with an API token or by hand, drawn on job trend charts, host health charts and incident timelines.
---

# Deployment markers

A job got twice as slow on Tuesday; a host's memory climbed from the
afternoon on; an incident opened an hour after lunch. Very often the answer
is *what was deployed just before*. Since 1.0.0, **deployment markers** put
that answer next to the charts: your CI records a marker on each deploy, and
Croncrow draws it as a vertical line where it matters.

## Where they show

| Where | Which markers |
|---|---|
| A job's **Trends** and **Resource usage** charts | Those on the job, on its host, and on one of its tags (or its host's) in the job's team |
| A host's **Health** charts | Those on the host and on its jobs |
| An incident's **timeline** | Those of its job (as on the job's charts), from 24 hours before it opened to its resolution |

Hover a line (or focus it with the keyboard) to read its title and time;
when the marker has a link, clicking the line opens it in a new tab. The
job's page also lists its recent markers under **Deployments**, where the
team's editors can delete one.

## What a marker is

| Field | |
|---|---|
| `title` | Required, 1 to 200 characters: `deploy v2.3`, `Release 2026.12` |
| `description` | Optional, at most 1,000 characters |
| `url` | Optional: the pipeline, the release or the merge request. `http` or `https` only, at most 2,048 characters, without credentials. It is shown as a link, never fetched by the server |
| `at` | Optional, now by default; within 7 days of now |
| `job_id`, `host_id` or `tag` | Exactly one: what was deployed |
| `team_id` | Only for a tag: the team whose jobs carry it |

A marker on a **job** or a **host** belongs to its team, and follows it
when it moves to another team. A marker on a **tag** belongs to the team
it was made in, and applies to that team's jobs carrying the tag, or whose
host does; a job of another team with the same tag does not show it.

## Recording markers from CI

An admin creates an API token in **Settings → API tokens** with the
**deploys:write** scope, preferably **limited to the team** whose jobs the
pipeline deploys: such a token can only mark that team's jobs, hosts and
tags, and a tag marker goes to its team without naming it. Keep the token
in your CI's secrets.

```bash
curl -fsS -X POST https://croncrow.example.com/api/deploys \
  -H "Authorization: Bearer $CRONCROW_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"tag": "billing", "title": "deploy v2.3", "url": "https://ci.example.com/pipelines/1234"}'
```

On one job (its id is in its page's address, `/jobs/<id>`), or one host:

```bash
curl -fsS -X POST https://croncrow.example.com/api/deploys \
  -H "Authorization: Bearer $CRONCROW_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"job_id": 42, "title": "Nightly export 1.8", "description": "Streams instead of loading everything"}'
```

The answer is `201` with the marker. A wrong body answers `400` with what
is wrong; a token without the scope, `403`; a job, host or team the token
does not reach, `404`.

### GitHub Actions

```yaml
- name: Mark the deploy in Croncrow
  if: success()
  env:
    CRONCROW_TOKEN: ${{ secrets.CRONCROW_TOKEN }}
  run: |
    jq -n --arg title "deploy ${GITHUB_REF_NAME}" \
          --arg url "${GITHUB_SERVER_URL}/${GITHUB_REPOSITORY}/actions/runs/${GITHUB_RUN_ID}" \
          '{tag: "billing", title: $title, url: $url}' |
    curl -fsS -X POST https://croncrow.example.com/api/deploys \
      -H "Authorization: Bearer ${CRONCROW_TOKEN}" \
      -H 'Content-Type: application/json' --data-binary @-
```

### GitLab CI

```yaml
mark-deploy:
  stage: .post
  image: alpine:3
  needs: [deploy]
  script:
    - apk add --no-cache curl jq
    - >
      jq -n --arg title "deploy ${CI_COMMIT_REF_NAME}" --arg url "${CI_PIPELINE_URL}"
      '{tag: "billing", title: $title, url: $url}' |
      curl -fsS -X POST https://croncrow.example.com/api/deploys
      -H "Authorization: Bearer ${CRONCROW_TOKEN}"
      -H 'Content-Type: application/json' --data-binary @-
```

`jq` builds the JSON, so a branch name with quotes cannot break it. Add
`CRONCROW_TOKEN` as a masked variable (GitLab) or a secret (GitHub).

## By hand

On a job's page, the team's editors add a marker on the job from the
**Deployments** panel. Markers on a host or a tag are made through the API.

## Who may do what

- Everyone who sees a team reads its markers; a read-only API token reads
  them too (`GET /api/deploys`).
- The team's **editors** and admins make and delete them; viewers cannot.
- An API token makes them only with the `deploys:write` scope, while the
  admin who created it is still one, and only in its team when it is
  limited to one. Tokens never delete markers.
- Every marker made or deleted is in the [audit log](./audit-log.md)
  (`deploy.create`, `deploy.delete`), with the API token's name.

## Limits

- 60 markers at once, then one a second, per API token or account (`429`
  beyond).
- A team keeps its **10,000** newest markers: one more drops its oldest.
- Markers are kept as long as the runs ([retention](./storage.md)), and go
  with their job, host or team.

The routes are in the [API reference](./api.md#deployment-markers).
