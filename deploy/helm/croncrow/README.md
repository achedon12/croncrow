# Croncrow Helm chart

Runs the [Croncrow](https://github.com/achedon12/croncrow) server in Kubernetes:
one pod with the web interface, the API and the SQLite database, a Service, an
optional Ingress, and a PersistentVolumeClaim for `/data`.

The agent that reports the cluster's own CronJobs is a separate deployment:
see [Kubernetes CronJobs](https://achedon12.github.io/croncrow/kubernetes).

## Install

The chart is in the repository, not in a chart repository yet:

```bash
git clone --depth 1 https://github.com/achedon12/croncrow.git
helm install croncrow ./croncrow/deploy/helm/croncrow \
  --namespace croncrow --create-namespace \
  --set config.publicUrl=https://croncrow.example.com
```

The chart's `appVersion` is the server version it was released with, and the
image tag defaults to it. Check out the tag of a release (`git clone --branch
v1.0.0 ...`) to install that version.

Then follow the notes printed by `helm install` to open the interface and
create the admin account.

## What it deploys

- A **Deployment with one replica** and the `Recreate` strategy. The database
  is SQLite: two pods must never open it at once, so the old pod is stopped
  before the new one starts, and the replica count is not a setting.
- A **PersistentVolumeClaim** (1 Gi, `ReadWriteOnce`) mounted at `/data`, kept
  when the release is uninstalled (`persistence.keep`). Or bring your own with
  `persistence.existingClaim`.
- A **Service** on port 8080 and, with `ingress.enabled`, an **Ingress**.
- The pod runs as the image's user (uid and gid `10001`, `fsGroup` 10001 so the
  volume is writable), with a read-only root filesystem (an `emptyDir` on
  `/tmp`), no capabilities, no privilege escalation, the `RuntimeDefault`
  seccomp profile and no ServiceAccount token.
- Startup, liveness and readiness probes on `GET /api/health`.

## Settings

Every server setting is an environment variable (the
[configuration reference](https://achedon12.github.io/croncrow/api#configuration)).
The `config` map renders them: each key is the variable's name without
`CRONCROW_`, in camelCase.

```yaml
config:
  publicUrl: https://croncrow.example.com   # CRONCROW_PUBLIC_URL
  trustedProxies: [10.42.0.0/16]            # CRONCROW_TRUSTED_PROXIES
  retentionDays: 60                         # CRONCROW_RETENTION_DAYS
  smtpHost: smtp.example.com                # CRONCROW_SMTP_HOST
  smtpFrom: croncrow@example.com
  oidcIssuer: https://auth.example.com
  oidcClientId: croncrow
```

Keys left out or empty keep the server's default. `values.schema.json` lists the
accepted keys, so a typo fails at install time instead of being ignored.

### Secrets

Secrets do not go in `config`. Put them in a Secret whose keys are the
variable names, and give its name to the chart:

```bash
kubectl -n croncrow create secret generic croncrow-secrets \
  --from-literal=CRONCROW_SETUP_TOKEN="$(openssl rand -hex 16)" \
  --from-literal=CRONCROW_SMTP_PASSWORD='...' \
  --from-literal=CRONCROW_OIDC_CLIENT_SECRET='...' \
  --from-literal=CRONCROW_SECRET_KEY="$(openssl rand -base64 32)"
```

```yaml
secrets:
  existingSecret: croncrow-secrets
```

Every key of that Secret becomes a variable (`envFrom`), including the
`CRONCROW_CFG_*` ones [configuration as code](https://achedon12.github.io/croncrow/config-as-code)
refers to. `secrets.create` with `secrets.values` makes the chart create the
Secret instead, at the cost of the values being stored in the Helm release
too. `extraEnv` takes any other variable, with `valueFrom` if needed.

### Behind an Ingress

The agents refuse plain HTTP: serve the interface over HTTPS.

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
  # The addresses the ingress controller connects from (its pods' range),
  # so the server reads the client address from X-Forwarded-For.
  trustedProxies: 10.42.0.0/16
```

## Values

| Key | Default | Description |
|---|---|---|
| `image.repository` | `achedon12/croncrow` | Also `ghcr.io/achedon12/croncrow`. |
| `image.tag` | the chart's `appVersion` | |
| `image.digest` | | `sha256:...`: pull by digest, the tag is ignored. |
| `image.pullPolicy` | `IfNotPresent` | |
| `imagePullSecrets` | `[]` | |
| `config` | `{}` | Server settings, see above. |
| `secrets.existingSecret` | | A Secret read with `envFrom`. |
| `secrets.create`, `secrets.values` | `false`, `{}` | A Secret created by the chart. |
| `extraEnv`, `extraEnvFrom` | `[]` | More variables. |
| `persistence.enabled` | `true` | `false`: an `emptyDir`, lost with the pod. |
| `persistence.existingClaim` | | Use this claim. |
| `persistence.storageClass` | | Empty: the default class; `-`: none. |
| `persistence.accessModes` | `[ReadWriteOnce]` | |
| `persistence.size` | `1Gi` | |
| `persistence.annotations` | `{}` | |
| `persistence.keep` | `true` | Keep the claim on `helm uninstall`. |
| `service.type`, `service.port` | `ClusterIP`, `8080` | |
| `service.annotations` | `{}` | |
| `ingress.enabled` | `false` | |
| `ingress.className`, `ingress.annotations`, `ingress.hosts`, `ingress.tls` | | As in any Ingress. |
| `serviceAccount.create`, `.name`, `.annotations` | `false` | The server does not use the Kubernetes API; no token is mounted. |
| `podAnnotations`, `podLabels` | `{}` | |
| `podSecurityContext` | uid/gid/fsGroup `10001`, non-root, `RuntimeDefault` | |
| `securityContext` | read-only root, no capabilities, no escalation | |
| `startupProbe`, `livenessProbe`, `readinessProbe` | on | `enabled` and the usual timings. |
| `resources` | requests 50m CPU and 64 Mi, limit 512 Mi | |
| `nodeSelector`, `tolerations`, `affinity`, `priorityClassName` | | |
| `extraVolumes`, `extraVolumeMounts` | `[]` | For example a CA bundle. |

## Upgrading

`helm upgrade` replaces the pod (stop, then start): the interface is
unavailable for a few seconds, and agents keep their results until it is back.
Database migrations run at startup; back up `/data` first, as for any upgrade
(see [Upgrading](https://achedon12.github.io/croncrow/upgrading)).

## Tests

`helm test <release>` checks that the Service answers `/api/health`.
