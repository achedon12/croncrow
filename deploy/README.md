# Deployment files

Ready-made files to run Croncrow somewhere else than with a plain
`docker run`. The [documentation](https://achedon12.github.io/croncrow/getting-started#other-ways-to-install)
explains how to use each of them.

| Folder | What |
|---|---|
| [`helm/croncrow`](helm/croncrow) | Helm chart for the server on Kubernetes ([docs](https://achedon12.github.io/croncrow/helm)). |
| [`ansible`](ansible) | Ansible role that installs the agent on a fleet ([docs](https://achedon12.github.io/croncrow/ansible)). |
| [`unraid/croncrow.xml`](unraid/croncrow.xml) | Unraid template for the server. |
| [`truenas/croncrow`](truenas/croncrow) | TrueNAS SCALE app, in the format of the [truenas/apps](https://github.com/truenas/apps) catalog. |
| [`casaos/croncrow`](casaos/croncrow) | CasaOS app (a compose file with its `x-casaos` metadata). |
| [`umbrel/croncrow`](umbrel/croncrow) | Umbrel app, in the format of [getumbrel/umbrel-apps](https://github.com/getumbrel/umbrel-apps). |

The chart and the role are checked in CI (`.github/workflows/deploy.yml`).

## App store templates

The Unraid, TrueNAS, CasaOS and Umbrel files run the server image
(`achedon12/croncrow`) with its data volume (`/data`) and port (8080). Each
was checked offline with the tools of its store where they exist, and its
container started with Docker, but has not yet been installed on the
platform itself: reports of how they behave there are welcome.

They target the version of the release they come with. When submitting one to
its store:

- **Unraid**: Community Applications reads templates from a repository
  registered with it; the file can also be used directly as a user template
  (copy it to `/boot/config/plugins/dockerMan/templates-user/my-croncrow.xml`).
  The container runs as uid 10001: give it the data folder first
  (`chown 10001:10001 /mnt/user/appdata/croncrow`).
- **TrueNAS SCALE**: copy `truenas/croncrow` to `ix-dev/community/croncrow` in a
  fork of truenas/apps, pin the image by digest in `ix_values.yaml`
  (`tag: "X.Y.Z@sha256:..."`), and run
  `python3 .github/scripts/ci.py --app croncrow --train community --test-file basic-values.yaml`
  (also with `settings-values.yaml`), which renders and starts the app. The
  icon and screenshots are hosted by TrueNAS once the app is accepted.
- **CasaOS**: copy `casaos/croncrow` to `Apps/Croncrow` in a fork of
  IceWhaleTech/CasaOS-AppStore. A short-lived `croncrow-init` container gives
  the data folder, which CasaOS creates as root, to the server's user.
- **Umbrel**: copy `umbrel/croncrow` to a fork of getumbrel/umbrel-apps, pin
  the image by digest, fill `submission` with the pull request's URL and add
  the gallery images, then run `npm run lint:apps -- croncrow --check-images`
  there. The server runs as `1000:1000`, the owner of Umbrel's app data.
