# Ansible role: croncrow_agent

Installs the [Croncrow](https://github.com/achedon12/croncrow) agent on Linux
hosts with systemd, the way `install.sh` does, for a whole fleet at once:

1. downloads `croncrow-agent-linux-<arch>` (`amd64`, `arm64` or `armv7`) of the
   chosen release, and checks it against the release's `checksums.txt` (the
   role stops when the list cannot be downloaded or has no valid entry for the
   binary; a binary that does not match is never installed);
2. installs it as `/usr/local/bin/croncrow-agent`;
3. registers the host with an enrollment token, which writes
   `/etc/croncrow/agent.yml` (mode 0600, with the host's own API key). The
   token comes from a variable meant to be kept in Ansible Vault, and every
   task that handles it has `no_log: true`;
4. keeps the agent's options in that file in line with the variables;
5. installs the hardened systemd unit of the packages
   (`files/croncrow-agent.service`, the same file as
   `packaging/croncrow-agent.service`, which CI checks), with a drop-in that
   points it at `/usr/local/bin`, then enables and starts `croncrow-agent`.

A later run changes nothing unless something differs: the binary is only
downloaded when its checksum is not the expected one, and the service is only
restarted when the binary, the unit or the options changed.

## Requirements

- Ansible 2.15 or later on the control node; Python on the hosts.
- Hosts: Linux with systemd, x86_64, aarch64 or armv7l, that can reach GitHub
  (or `croncrow_agent_download_url`) and the server over HTTPS.
- An enrollment token created in Croncrow (**Settings → Agents**) with enough
  uses for the hosts to register, and a lifetime long enough for the run.

## Usage

```ini
# inventory.ini
[croncrow_agents]
web1.example.com
db1.example.com
```

```yaml
# group_vars/croncrow_agents/vars.yml
croncrow_agent_server_url: https://croncrow.example.com
croncrow_agent_version: 0.6.0
croncrow_agent_enrollment_token: "{{ vault_croncrow_enrollment_token }}"
```

```bash
ansible-vault create group_vars/croncrow_agents/vault.yml
# vault_croncrow_enrollment_token: ccen_...
ansible-playbook -i inventory.ini playbook.yml --ask-vault-pass
```

`playbook.yml` in this folder is that example playbook; `ansible.cfg` makes the
role found from here. To use the role from your own repository, copy the
`croncrow_agent` folder into your roles path.

## Variables

| Variable | Default | |
|---|---|---|
| `croncrow_agent_server_url` | | Server URL, `https://`. Required. |
| `croncrow_agent_enrollment_token` | | Enrollment token, used once per host. Keep it in a vault. |
| `croncrow_agent_version` | `latest` | `X.Y.Z`: pin it to the server's version. |
| `croncrow_agent_download_url` | `https://github.com/achedon12/croncrow/releases` | Base URL of the releases (a mirror). |
| `croncrow_agent_hostname` | | Name reported instead of the hostname, at registration. |
| `croncrow_agent_allow_crontab_edits` | `true` | Let the server switch full tracking on and off. |
| `croncrow_agent_allow_run_now` | `false` | Let admins start a job now from Croncrow. |
| `croncrow_agent_self_update` | `false` | Let admins update the agent from Croncrow (keep `croncrow_agent_version: latest` then, or the role puts the pinned version back). |
| `croncrow_agent_force_register` | `false` | Register again (new API key) even if the host has a configuration. |
| `croncrow_agent_insecure` | `false` | Allow a plain `http://` server URL. Testing only. |
| `croncrow_agent_insecure_download` | `false` | Allow downloading over `http://`. Testing only; the checksum is still checked. |

The variables are checked against `meta/argument_specs.yml` before the role
runs.

## Hosts with a package or install.sh

- A host where the agent comes from the `.deb` or `.rpm` package is refused:
  upgrade it with apt or dnf.
- A host set up by `install.sh` is taken over: its configuration is kept (no
  new registration), its unit is replaced by the packages' one with this role's
  drop-in, and `install.sh`'s `self-update.conf` drop-in is removed.

## Tests

```bash
pip install -r requirements-dev.txt
ansible-lint                                   # production profile, see .ansible-lint
ansible-playbook --syntax-check -i localhost, playbook.yml
sh tests/run.sh                                # needs Docker
```

`tests/run.sh` starts a Croncrow server and a local copy of a release, runs
the role in a Debian container with systemd, and checks the install, the
registration, that the token is never printed, that a second run and a check
run change nothing, and that a binary not matching `checksums.txt`, or missing
from it, is refused.
