---
description: Run the Croncrow server in Kubernetes with its Helm chart, with a persistent volume for the SQLite database, an Ingress, settings as values and secrets from a Secret.
---

# Server on Kubernetes (Helm)

The repository has a Helm chart for the server, in
[`deploy/helm/croncrow`](https://github.com/achedon12/croncrow/tree/develop/deploy/helm/croncrow).
It runs the same image as Docker (`achedon12/croncrow`), with a
PersistentVolumeClaim for `/data`.

This page is about the **server**. To watch the CronJobs of a cluster, the
agent runs in it in cluster mode: see [Kubernetes CronJobs](./kubernetes.md).

## Install

The chart is not published in a chart repository yet: install it from a copy
of the repository, at the tag of the version you want.

```bash
git clone --depth 1 --branch v0.8.0 https://github.com/achedon12/croncrow.git
helm install croncrow ./croncrow/deploy/helm/croncrow \
  --namespace croncrow --create-namespace \
  --set config.publicUrl=https://croncrow.example.com
```

The image tag defaults to the chart's `appVersion`, the release the chart
comes with. Then, as with Docker, create the admin account with the one-time
setup address from the log:

```bash
kubectl -n croncrow logs deploy/croncrow | grep setup
```

Without an Ingress, reach the interface with
`kubectl -n croncrow port-forward svc/croncrow 8080:8080`. Agents need HTTPS:
see [Behind an Ingress](#behind-an-ingress).

## What the chart deploys

- **One replica, `Recreate` strategy.** The database is SQLite, which only one
  process may open: an upgrade stops the old pod before starting the new one,
  and the replica count is not a setting. The interface is unavailable for a
  few seconds; agents keep their results meanwhile and send them afterwards.
- **A PersistentVolumeClaim** of 1 Gi (`ReadWriteOnce`) on `/data`, kept when
  the release is uninstalled. `persistence.existingClaim` uses a claim of yours
  instead.
- **A Service** on port 8080 and, when enabled, **an Ingress**.
- **A locked-down pod**: the image's user (uid and gid `10001`, with
  `fsGroup: 10001` so the volume is writable), `runAsNonRoot`, a read-only root
  filesystem with an `emptyDir` on `/tmp`, every capability dropped, no
  privilege escalation, the `RuntimeDefault` seccomp profile, no
  ServiceAccount token (the server does not talk to the Kubernetes API) and
  no service links (they would add `CRONCROW_*` variables of their own).
- **Probes** on `GET /api/health`: startup (up to 5 minutes, for migrations on
  a large database), liveness and readiness.

## Settings

Every setting of the [configuration reference](./api.md#configuration) can be
given in the `config` map of the values: the key is the variable's name
without `CRONCROW_`, in camelCase.

```yaml
config:
  publicUrl: https://croncrow.example.com   # CRONCROW_PUBLIC_URL
  retentionDays: 60                         # CRONCROW_RETENTION_DAYS
  trustedProxies: [10.42.0.0/16]            # a list is joined with commas
  smtpHost: smtp.example.com                # CRONCROW_SMTP_HOST
  smtpFrom: croncrow@example.com
  oidcIssuer: https://auth.example.com      # CRONCROW_OIDC_ISSUER
  oidcClientId: croncrow
```

A key left out keeps the server's default. The chart's `values.schema.json`
knows every key, so a misspelt one is refused by `helm install` rather than
silently ignored.

### Secrets

Passwords and keys stay out of the values. Create a Secret whose keys are the
variables' names, and point the chart at it:

```bash
kubectl -n croncrow create secret generic croncrow-secrets \
  --from-literal=CRONCROW_SETUP_TOKEN="$(openssl rand -hex 16)" \
  --from-literal=CRONCROW_SMTP_PASSWORD='the SMTP password' \
  --from-literal=CRONCROW_OIDC_CLIENT_SECRET='the client secret' \
  --from-literal=CRONCROW_SECRET_KEY="$(openssl rand -base64 32)"
```

```yaml
secrets:
  existingSecret: croncrow-secrets
```

Each key of the Secret becomes a variable, `CRONCROW_CFG_*` ones for
[configuration as code](./config-as-code.md) included. With
`CRONCROW_SETUP_TOKEN` set, the setup address is
`<public URL>/setup?token=<that token>` and the log no longer prints it.
The Secret can come from any tool that writes Secrets (External Secrets,
Sealed Secrets, SOPS…).

For a test, `secrets.create: true` with `secrets.values` makes the chart create
the Secret itself; the values are then stored in the Helm release as well.

### Behind an Ingress

```yaml
ingress:
  enabled: true
  className: nginx
  annotations:
    cert-manager.io/cluster-issuer: letsencrypt
  hosts:
    - host: croncrow.example.com
      paths:
        - path: /
          pathType: Prefix
  tls:
    - secretName: croncrow-tls
      hosts: [croncrow.example.com]
config:
  publicUrl: https://croncrow.example.com
  # The range the ingress controller's pods connect from (the cluster's pod
  # network), so that the login limits see the client's real address.
  trustedProxies: 10.42.0.0/16
```

Any other proxy works the same way: see [Reverse proxy](./reverse-proxy.md).

## Values

The full list, with their defaults, is in the chart's
[`values.yaml`](https://github.com/achedon12/croncrow/blob/develop/deploy/helm/croncrow/values.yaml)
and [README](https://github.com/achedon12/croncrow/blob/develop/deploy/helm/croncrow/README.md).
The ones most often changed:

| Key | Default | |
|---|---|---|
| `image.repository` | `achedon12/croncrow` | Or `ghcr.io/achedon12/croncrow`. |
| `image.tag` / `image.digest` | the chart's `appVersion` | A digest (`sha256:…`) wins over the tag. |
| `config` | `{}` | Server settings, as above. |
| `secrets.existingSecret` | | Secret read with `envFrom`. |
| `extraEnv`, `extraEnvFrom` | `[]` | More variables (`valueFrom` allowed). |
| `persistence.enabled` | `true` | `false` keeps the data in an `emptyDir`, lost with the pod. |
| `persistence.existingClaim` | | Use this claim instead of creating one. |
| `persistence.storageClass`, `.size` | default class, `1Gi` | |
| `persistence.keep` | `true` | Keep the claim on `helm uninstall`. |
| `ingress.*` | off | Class, annotations, hosts and TLS, as in any Ingress. |
| `resources` | 50m CPU and 64 Mi requested, 512 Mi limit | |
| `nodeSelector`, `tolerations`, `affinity` | | |
| `extraVolumes`, `extraVolumeMounts` | `[]` | A CA bundle for SMTP or OIDC, for example. |

## Backups and upgrades

Everything is in the volume: the database, its [daily backups](./backups.md)
and the setup token. Back the volume up like any other (a CSI snapshot,
Velero…), or copy a backup out of the pod:

```bash
kubectl -n croncrow exec deploy/croncrow -- ls /data/backups
kubectl -n croncrow cp croncrow/<pod name>:/data/backups/<file> ./croncrow-backup.db
```

(`kubectl cp` needs `tar` in the image, which the image has.) To upgrade,
check [Upgrading](./upgrading.md), then `helm upgrade` with the chart of the
new version. `helm test croncrow` checks that the Service answers
`/api/health`.
