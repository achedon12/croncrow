---
description: Install the Croncrow agent on a fleet of Linux servers with Ansible, with the release binary checked against checksums.txt, the enrollment token kept in Ansible Vault and the hardened systemd unit.
---

# Deploy the agent with Ansible

For more than a few servers, the repository has an Ansible role,
[`deploy/ansible/croncrow_agent`](https://github.com/achedon12/croncrow/tree/develop/deploy/ansible),
that does what the [install script](./getting-started.md#_4-install-the-agent-on-a-server)
does, on every host of an inventory:

1. downloads the agent binary of the chosen release for the host's
   architecture (`amd64`, `arm64` or `armv7`) and checks it against the
   release's `checksums.txt`. The role stops if the list cannot be downloaded
   or has no entry for the binary, and a binary that does not match is never
   installed;
2. installs it as `/usr/local/bin/croncrow-agent`;
3. registers the host with an enrollment token, kept in Ansible Vault. The
   token is handed to `croncrow-agent register` in its environment, and every
   task that touches it has `no_log: true`, so it never shows in the output,
   even with `-vvv`;
4. sets the agent's options in `/etc/croncrow/agent.yml`;
5. installs the hardened systemd unit of the [packages](./agent.md#install-from-a-package)
   (with a drop-in that points it at `/usr/local/bin`), enables and starts
   `croncrow-agent`.

The role is idempotent: run it again and nothing changes, unless the version
or an option did. The binary is downloaded only when it does not match the
release's checksum, and the service restarts only when the binary, the unit
or the options changed. It supports Linux hosts with systemd.

## Usage

Copy the `croncrow_agent` folder into your roles path (or use
`deploy/ansible` as it is: its `ansible.cfg` finds the role), then:

1. In Croncrow, open **Settings → Agents** and create an enrollment token with
   enough uses for every host (or no limit) and a lifetime long enough for the
   run.
2. Store it in a vault:

   ```bash
   ansible-vault create group_vars/croncrow_agents/vault.yml
   ```

   ```yaml
   vault_croncrow_enrollment_token: ccen_…
   ```

3. Set the role's variables:

   ```yaml
   # group_vars/croncrow_agents/vars.yml
   croncrow_agent_server_url: https://croncrow.example.com
   croncrow_agent_version: 0.9.0      # the server's version
   croncrow_agent_enrollment_token: "{{ vault_croncrow_enrollment_token }}"
   ```

4. Run the playbook:

   ```yaml
   # playbook.yml
   - name: Install the Croncrow agent
     hosts: croncrow_agents
     become: true
     roles:
       - role: croncrow_agent
   ```

   ```bash
   ansible-playbook -i inventory.ini playbook.yml --ask-vault-pass
   ```

Within a minute the hosts show up under **Hosts**. The token is only used for
hosts that are not registered yet: once they all are, it can be revoked, and
later runs (to upgrade the agent, or change an option) do not need it.

To upgrade the fleet, change `croncrow_agent_version` and run the playbook
again.

## Variables

| Variable | Default | |
|---|---|---|
| `croncrow_agent_server_url` | | The server's URL, `https://`. Required. |
| `croncrow_agent_enrollment_token` | | The enrollment token, for the hosts not registered yet. |
| `croncrow_agent_version` | `latest` | `X.Y.Z`, or `latest`. Pin it to the server's version. |
| `croncrow_agent_download_url` | `https://github.com/achedon12/croncrow/releases` | Where releases are downloaded from (`<url>/download/vX.Y.Z/…`), for a mirror. |
| `croncrow_agent_hostname` | | The name reported instead of the hostname, at registration. |
| `croncrow_agent_allow_crontab_edits` | `true` | `false` forbids any crontab edit, so no [full tracking](./agent.md#forbidding-any-edit-on-a-host). |
| `croncrow_agent_allow_run_now` | `false` | Lets admins [start a job now](./agent.md#run-now). |
| `croncrow_agent_self_update` | `false` | Lets admins [update the agent](./agent.md#updating-agents) from Croncrow. Keep `croncrow_agent_version: latest` with it, or the next run puts the pinned version back. |
| `croncrow_agent_force_register` | `false` | Registers again, with a new API key, even if the host has a configuration. |
| `croncrow_agent_insecure` | `false` | Allows a plain `http://` server URL. Testing only. |
| `croncrow_agent_insecure_download` | `false` | Allows downloading over `http://`. Testing only: the checksum is still checked. |

## Hosts already set up

- A host where the agent comes from the `.deb` or `.rpm` package is refused:
  upgrade it with apt or dnf, or remove the package first.
- A host set up with `install.sh` is taken over as it is: its configuration
  and API key are kept, its unit is replaced by the role's.

## How it is tested

The role passes `ansible-lint` with the production profile. Its test,
`deploy/ansible/tests/run.sh`, starts a Croncrow server and a local copy of a
release in Docker, runs the role in a Debian container with systemd, and
checks that the agent is installed, registered and reporting, that the token
never shows in the output, that a second run and a check run change nothing,
and that a binary that does not match `checksums.txt`, or is missing from it,
is refused and leaves the installed one in place. CI runs both, and checks
that the role's unit file is the same as the packages'.
