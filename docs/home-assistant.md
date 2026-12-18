---
description: Show Croncrow's failing jobs, missed runs and offline hosts in Home Assistant with REST sensors on the read-only API, and trigger automations from Croncrow alerts with a webhook.
---

# Home Assistant

Croncrow fits in a [Home Assistant](https://www.home-assistant.io/) setup
in two ways, both with plain YAML and no custom integration:

- **Sensors** read Croncrow's read-only API: how many jobs fail, how many
  missed their run, how many hosts are offline, and the state of the jobs
  that matter most to you.
- **Automations** fire on Croncrow's alerts, sent by a webhook channel to a
  Home Assistant webhook trigger: a phone notification, a light turning red,
  whatever you like.

## Sensors from the API

### An API token

Create a read-only token in Croncrow, under **Settings → API tokens**, and put
it in Home Assistant's `secrets.yaml` with the `Bearer ` prefix:

```yaml
# secrets.yaml
croncrow_token: "Bearer ccro_…"
```

The token can only read (see [API tokens](./api.md#api-tokens)): it never
sees run output, settings or channels, and it is revoked in one click.

### Overview sensors

[`GET /api/overview`](./api.md#overview) holds the counts the dashboard shows.
One request feeds several sensors:

```yaml
# configuration.yaml
rest:
  - resource: https://croncrow.example.com/api/overview
    headers:
      Authorization: !secret croncrow_token
    scan_interval: 60
    sensor:
      - name: Croncrow failing jobs
        unique_id: croncrow_failing_jobs
        value_template: "{{ value_json.jobs.failing }}"
        state_class: measurement
        icon: mdi:alert-circle-outline
      - name: Croncrow missed jobs
        unique_id: croncrow_missed_jobs
        value_template: "{{ value_json.jobs.missed }}"
        state_class: measurement
        icon: mdi:timer-alert-outline
        json_attributes:
          - missed
      - name: Croncrow offline hosts
        unique_id: croncrow_offline_hosts
        value_template: "{{ value_json.hosts.offline }}"
        state_class: measurement
        icon: mdi:server-off
      - name: Croncrow jobs
        unique_id: croncrow_jobs
        value_template: "{{ value_json.jobs.total }}"
        state_class: measurement
        icon: mdi:calendar-clock
    binary_sensor:
      - name: Croncrow problem
        unique_id: croncrow_problem
        device_class: problem
        value_template: >
          {{ value_json.jobs.failing + value_json.jobs.missed + value_json.hosts.offline > 0 }}
```

- `jobs.failing` and `jobs.missed` count the jobs whose latest run failed, or
  was missed. `jobs` also has `ok`, `running`, `unknown` and `total`.
- `hosts.offline` counts the hosts whose agent stopped reporting; `hosts`
  also has `online` and `total`.
- The *missed jobs* sensor keeps the list of those jobs (`missed`: each with
  `id`, `label`, `hostname` and `type`) as an attribute, to show in a card.

Every 60 seconds is plenty: Croncrow checks for missed runs and offline hosts
every 30 seconds.

### One binary sensor per job

For the jobs you care most about, [`GET /api/jobs/{id}`](./api.md#jobs) gives
the job's `status`: `ok`, `failing`, `missed`, `running` or `unknown`. The
job's id is in the address of its page (`/jobs/12`).

```yaml
rest:
  - resource: https://croncrow.example.com/api/jobs/12
    headers:
      Authorization: !secret croncrow_token
    scan_interval: 120
    binary_sensor:
      - name: Backup job
        unique_id: croncrow_job_12
        device_class: problem
        value_template: "{{ value_json.status in ['failing', 'missed'] }}"
        json_attributes:
          - label
          - hostname
          - status
          - schedule
          - next_run_at
          - last_run
```

The `last_run` attribute holds the latest run: `status`, `started_at`,
`ended_at`, `duration_ms` and `exit_code`. Add one block per job.

### Template sensors

Template sensors turn those numbers into something to show or to automate on,
like one word for the whole fleet and the time of the backup's last run:

```yaml
template:
  - sensor:
      - name: Croncrow status
        unique_id: croncrow_status
        icon: mdi:crow
        state: >
          {% if states('sensor.croncrow_failing_jobs') | int(0) > 0 %}
            failing
          {% elif states('sensor.croncrow_missed_jobs') | int(0) > 0 %}
            missed
          {% elif states('sensor.croncrow_offline_hosts') | int(0) > 0 %}
            host offline
          {% else %}
            ok
          {% endif %}
      - name: Backup last run
        unique_id: croncrow_job_12_last_run
        device_class: timestamp
        state: >
          {% set run = state_attr('binary_sensor.backup_job', 'last_run') %}
          {{ run.started_at if run else none }}
```

## Automations from alerts

Polling is fine for a dashboard; for an automation, let Croncrow call Home
Assistant as soon as something happens.

### The trigger

Create an automation with a **webhook trigger**. Pick a long random id (it
is the only thing that protects the webhook), for example the output of
`openssl rand -hex 16`:

```yaml
# automations.yaml
- alias: Croncrow alert
  triggers:
    - trigger: webhook
      webhook_id: croncrow-5d1f0c7e9a2b4c3d8e6f7a1b2c3d4e5f
      allowed_methods:
        - POST
      local_only: true
  conditions:
    - condition: template
      value_template: "{{ trigger.json.critical }}"
  actions:
    - action: notify.mobile_app_my_phone
      data:
        title: "{{ trigger.json.title }}"
        message: "{{ trigger.json.message }}"
        data:
          url: "{{ trigger.json.link }}"
```

`local_only: true` accepts calls from your local network only, where
Croncrow usually is; set it to `false` if Croncrow reaches Home Assistant
from the internet.

### The channel

In Croncrow, under **Notifications**, add a **Webhook** channel:

- **URL**: `http://192.168.1.20:8123/api/webhook/croncrow-5d1f0c7e9a2b4c3d8e6f7a1b2c3d4e5f`
  (your Home Assistant's address and the webhook id). Croncrow masks the id
  once saved. A Home Assistant on the same machine as Croncrow, reached
  through `127.0.0.1`, needs `CRONCROW_NOTIFY_ALLOW_LOOPBACK=true` (see
  [Configuration](./configuration.md)); its LAN address works without it.
- **Events**: the ones that should trigger the automation.
- **Custom body and headers → Body template**: a body shaped for the
  automation, here with a `critical` flag for failures and offline hosts
  (see [Custom webhook bodies](./alerts.md#custom-webhook-bodies) for every
  field):

```
{
  "event": {{json .event}},
  "critical": {{if or (eq .event "failure") (eq .event "host_offline")}}true{{else}}false{{end}},
  "title": {{json .title}},
  "message": {{json .message}},
  "job": {{json .job_label}},
  "host": {{json .host}},
  "exit_code": {{json .exit_code}},
  "link": {{json .url}}
}
```

Click **Preview** to see the body with sample data, save, then **Send a
test**: the test arrives with `"event": "test"` and `"critical": false`, so
look for it in the automation's traces rather than on your phone.

Without a template, the channel sends Croncrow's own JSON, which the
automation can use just as well: `trigger.json.title`, `trigger.json.job`,
`trigger.json.status`, `trigger.json.exit_code` (see the
[API reference](./api.md#alerts-and-notification-channels)).

### The weekly digest

A channel that also receives the **weekly digest** gets
`"event": "digest"`. A second automation on the same webhook can, for
example, keep it as a persistent notification:

```yaml
- alias: Croncrow weekly digest
  triggers:
    - trigger: webhook
      webhook_id: croncrow-5d1f0c7e9a2b4c3d8e6f7a1b2c3d4e5f
      allowed_methods:
        - POST
      local_only: true
  conditions:
    - condition: template
      value_template: "{{ trigger.json.event == 'digest' }}"
  actions:
    - action: persistent_notification.create
      data:
        title: "{{ trigger.json.title }}"
        message: "{{ trigger.json.message }}"
```
