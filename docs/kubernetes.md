---
description: Run the Croncrow agent in a Kubernetes cluster to discover its CronJobs, follow the Jobs they start and their logs, and flag missed runs, with a read-only ServiceAccount and a minimal RBAC manifest.
---

# Kubernetes CronJobs

The agent can run inside a Kubernetes cluster, in **cluster mode**: instead of
the crontabs and timers of a machine, it reports the cluster's CronJobs, and
turns the Jobs they start into runs. The cluster shows up as one host in
Croncrow, under the name you give it.

What you get for each CronJob:

- its schedule in plain words, in its time zone (`spec.timeZone`), and its
  next runs;
- every run: start and end times, success or failure, the exit code of the
  pod's container and the pod's logs (the last 2000 lines, capped like any
  other run's output);
- alerts when a run fails, or when a scheduled run did not start within the
  grace period. A **suspended** CronJob (`spec.suspend: true`) is shown as
  such, and no run is expected, nor flagged as missed, while it is suspended.

The agent only reads: it needs `get`, `list` and `watch` on `cronjobs`, `jobs`,
`pods` and `pods/log`, and its HTTP client refuses any other method than GET.

To run the Croncrow **server** in Kubernetes as well, see the
[Helm chart](./helm.md).

## How it works

Every interval (60 s by default) the agent lists the CronJobs (in every
namespace, or in the ones you list), then the Jobs, by pages of 250. A Job
owned by a CronJob (its `ownerReferences`) becomes a run: its start when it is
first seen running, its end once it has completed or failed. For a finished
Job, the agent reads its pods (the `job-name` label), takes the last one
started, and reads the exit code of its containers and their logs (at most 4
containers, 2000 lines and the output limit each). At most 50 finished Jobs are
read per cycle; the rest wait for the next one. What was already reported is
kept in the agent's state, so a restart sends nothing twice.

Kubernetes only keeps the last few Jobs of each CronJob
(`successfulJobsHistoryLimit`, 3 by default, and `failedJobsHistoryLimit`, 1):
a Job deleted before the agent saw it is not in the history. With the default
interval this only matters for CronJobs that run more often than every
minute or so. A Job deleted while it was running is ended with an unknown
outcome.

The exit code is the first non-zero one of the last pod's containers. When a
Job failed and no container says how (the pod was deleted, the deadline
passed), the run fails with exit code 1 and the reason Kubernetes gives
(`DeadlineExceeded: …`) at the end of its output.

The ServiceAccount token is read again before each request (Kubernetes rotates
it), API errors are logged and retried at the next cycle, and the CronJobs of
the last good list are kept meanwhile, so a short outage of the API server
does not make them look removed.

### Time zones

A CronJob with `spec.timeZone` is evaluated in that zone. Without it,
Kubernetes uses the zone of the `kube-controller-manager`, UTC on almost every
cluster; if yours is different, start the agent with `--timezone` (or set
`kubernetes.timezone` in its config). A schedule written the old way, with a
leading `CRON_TZ=Europe/Paris`, uses that zone.

## Install

The agent ships in the server image (`achedon12/croncrow` or
`ghcr.io/achedon12/croncrow`, `/usr/local/bin/croncrow-agent`): use the same
version as your server. It runs as an unprivileged user with a read-only root
filesystem; it only needs a small volume for its config (written at the first
start, it holds the host's key) and its state.

1. In Croncrow, go to **Agents** and create an enrollment token.
2. Apply the manifest below, after setting the server URL, the cluster's name
   and the token:

```yaml
apiVersion: v1
kind: Namespace
metadata:
  name: croncrow
---
apiVersion: v1
kind: ServiceAccount
metadata:
  name: croncrow-agent
  namespace: croncrow
---
# Read-only access to CronJobs, Jobs, pods and their logs.
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: croncrow-agent
rules:
  - apiGroups: ["batch"]
    resources: ["cronjobs", "jobs"]
    verbs: ["get", "list", "watch"]
  - apiGroups: [""]
    resources: ["pods", "pods/log"]
    verbs: ["get", "list", "watch"]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRoleBinding
metadata:
  name: croncrow-agent
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: ClusterRole
  name: croncrow-agent
subjects:
  - kind: ServiceAccount
    name: croncrow-agent
    namespace: croncrow
---
# The enrollment token, used once at the first start.
apiVersion: v1
kind: Secret
metadata:
  name: croncrow-enrollment
  namespace: croncrow
type: Opaque
stringData:
  token: "ccen_…"
---
# The agent's config (with its key) and state.
apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: croncrow-agent
  namespace: croncrow
spec:
  accessModes: ["ReadWriteOnce"]
  resources:
    requests:
      storage: 64Mi
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: croncrow-agent
  namespace: croncrow
spec:
  replicas: 1
  strategy:
    type: Recreate
  selector:
    matchLabels:
      app: croncrow-agent
  template:
    metadata:
      labels:
        app: croncrow-agent
    spec:
      serviceAccountName: croncrow-agent
      securityContext:
        runAsNonRoot: true
        runAsUser: 10001
        runAsGroup: 10001
        fsGroup: 10001
        seccompProfile:
          type: RuntimeDefault
      containers:
        - name: agent
          image: achedon12/croncrow:0.3.0
          command: ["croncrow-agent", "kubernetes"]
          env:
            - name: CRONCROW_SERVER
              value: "https://croncrow.example.com"
            - name: CRONCROW_CLUSTER_NAME
              value: "k8s-prod"
            # - name: CRONCROW_NAMESPACES
            #   value: "batch, reports"
            - name: CRONCROW_TOKEN
              valueFrom:
                secretKeyRef:
                  name: croncrow-enrollment
                  key: token
          securityContext:
            allowPrivilegeEscalation: false
            readOnlyRootFilesystem: true
            capabilities:
              drop: ["ALL"]
          resources:
            requests:
              cpu: 10m
              memory: 32Mi
            limits:
              memory: 128Mi
          volumeMounts:
            - name: data
              mountPath: /var/lib/croncrow
      volumes:
        - name: data
          persistentVolumeClaim:
            claimName: croncrow-agent
```

At its first start, the agent registers with the token and writes its config
to `/var/lib/croncrow/agent.yml` on the volume; its state goes to
`/var/lib/croncrow/state`. Later starts read that config and no longer need the
token: you can delete the Secret once the cluster shows up in Croncrow.

Keep one replica: two agents would report the same runs. Some storage classes
round the claim up to their smallest size; that is fine.

The volume must persist: an `emptyDir` would lose the agent's key when the pod
is rescheduled, and an enrollment token only works once. `fsGroup` makes it
writable by the agent's user on most storage classes; the agent creates
`state/` itself.

### Options

`croncrow-agent kubernetes` takes:

| Flag | Environment | Default | Description |
|---|---|---|---|
| `--server` | `CRONCROW_SERVER` | | The server's URL, for the first start. |
| | `CRONCROW_TOKEN` | | The enrollment token, for the first start (or `--token-file`). |
| `--cluster-name` | `CRONCROW_CLUSTER_NAME` | `kubernetes` | The name the cluster is shown under. |
| `--namespaces` | `CRONCROW_NAMESPACES` | all | Comma-separated namespaces to read. The ClusterRole above can then be a Role and a RoleBinding in each of them. |
| `--timezone` | | `UTC` | Zone of the CronJobs without `spec.timeZone`. |
| `--config` | | `/var/lib/croncrow/agent.yml` | The config file. |
| `--insecure` | | `false` | Allow a plain `http://` server URL. |
| `--debug` | | `false` | Verbose logging. |

The flags only matter at the first start; after it, change the config file
(its `kubernetes:` section, see [the agent's configuration](./agent.md#configuration-file)).

## What changes compared to a host

- The host is the cluster: its OS reads `Kubernetes v1.31.2` (the API server's
  version) and its log source `kubernetes`. The agent reads nothing of the node
  it runs on: no crontab, timer or journal.
- Full tracking does not apply: Kubernetes already gives the exit code and the
  logs of every run.
- The cluster is offline in Croncrow when the agent stops sending heartbeats,
  like any host.
- A 0.2 server ignores CronJobs (it does not know the type): upgrade the
  server first.
