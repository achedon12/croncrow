---
description: Sign in to Croncrow with an LDAP directory (OpenLDAP, Active Directory, FreeIPA, LLDAP…), over TLS only, with roles and team memberships from directory groups, copy-paste setups and the security details.
---

# LDAP and Active Directory

Croncrow can let people sign in with their directory username and password:
OpenLDAP, Active Directory, FreeIPA, 389 Directory Server, LLDAP, or any LDAPv3
server. It works next to passwords and [single sign-on](./sso.md), or instead
of passwords, and it is off until you set `CRONCROW_LDAP_URL`.

The login page then shows a **Sign in with *LDAP*** form (the label is
`CRONCROW_LDAP_NAME`) that asks for a username, not an email. With password
sign-in on too, a switch above the form goes to the email and password form.

## How a sign-in works

1. Croncrow connects to the directory **over TLS**: `ldaps://` from the
   start, or `ldap://` followed by StartTLS before anything else. There is no
   way to send a password in clear: a server that refuses StartTLS refuses
   the sign-in.
2. It binds as the **service account** (`CRONCROW_LDAP_BIND_DN`) and searches
   `CRONCROW_LDAP_USER_BASE` with `CRONCROW_LDAP_USER_FILTER`, where
   `{username}` is what the person typed, escaped. **Exactly one** entry must
   match: none, or several, is a failed sign-in.
3. It reads the person's groups when roles or teams come from groups.
4. It binds **as that entry** with the password the person typed. An empty
   password is refused before anything reaches the directory: many servers
   accept an empty password for any DN, as an "unauthenticated bind".
5. It finds the Croncrow account (see [Accounts](#accounts)), applies the
   groups, asks for the [second factor](./two-factor.md) when the account has
   one, and opens the same session as a password sign-in.

Without a service account, `CRONCROW_LDAP_USER_DN` builds the person's DN from
the username instead (step 2), and the person binds directly; their own entry
and groups are then read with their own rights.

## OpenLDAP

People under `ou=people`, `groupOfNames` groups under `ou=groups` with the
`memberof` overlay, a read-only service account:

```yaml
services:
  croncrow:
    environment:
      CRONCROW_LDAP_URL: ldaps://ldap.example.com
      CRONCROW_LDAP_BIND_DN: cn=croncrow,ou=services,dc=example,dc=com
      CRONCROW_LDAP_BIND_PASSWORD_FILE: /run/secrets/ldap_bind_password
      CRONCROW_LDAP_USER_BASE: ou=people,dc=example,dc=com
      # The default filter: (&(objectClass=person)(uid={username}))
      CRONCROW_LDAP_ADMIN_GROUPS: cn=croncrow-admins,ou=groups,dc=example,dc=com
      CRONCROW_LDAP_MEMBER_GROUPS: cn=croncrow-users,ou=groups,dc=example,dc=com
      CRONCROW_LDAP_TEAM_GROUPS: >-
        cn=ops,ou=groups,dc=example,dc=com=Ops:editor;
        cn=dba,ou=groups,dc=example,dc=com=Databases:admin
      CRONCROW_LDAP_CREATE_USERS: "true"
      CRONCROW_LDAP_NAME: Example LDAP
    secrets:
      - ldap_bind_password
```

The identifying attribute is `entryUUID` (OpenLDAP, 389 DS, FreeIPA, LLDAP
have it). Without the `memberof` overlay, search the groups instead:

```yaml
      CRONCROW_LDAP_GROUP_BASE: ou=groups,dc=example,dc=com
      CRONCROW_LDAP_GROUP_FILTER: (&(objectClass=groupOfNames)(member={dn}))
      # posixGroup lists names, not DNs: (&(objectClass=posixGroup)(memberUid={username}))
```

The service account only needs to **read** the people and groups (search, and
the `entryUUID`, `mail`, `cn` and `memberOf` attributes). For example, in
OpenLDAP's ACLs: `by dn.exact="cn=croncrow,ou=services,dc=example,dc=com" read`.

## Active Directory

```yaml
services:
  croncrow:
    environment:
      CRONCROW_LDAP_URL: ldaps://dc1.corp.example.com
      CRONCROW_LDAP_CA_FILE: /etc/croncrow/corp-root-ca.pem
      CRONCROW_LDAP_BIND_DN: CN=svc-croncrow,OU=Service Accounts,DC=corp,DC=example,DC=com
      CRONCROW_LDAP_BIND_PASSWORD_FILE: /run/secrets/ldap_bind_password
      CRONCROW_LDAP_USER_BASE: OU=Staff,DC=corp,DC=example,DC=com
      CRONCROW_LDAP_USER_FILTER: (&(objectClass=user)(objectCategory=person)(sAMAccountName={username})(!(userAccountControl:1.2.840.113556.1.4.803:=2)))
      CRONCROW_LDAP_ID_ATTRIBUTE: objectGUID
      CRONCROW_LDAP_NAME_ATTRIBUTE: displayName
      CRONCROW_LDAP_ADMIN_GROUPS: CN=Croncrow Admins,OU=Groups,DC=corp,DC=example,DC=com
      CRONCROW_LDAP_MEMBER_GROUPS: CN=Croncrow Users,OU=Groups,DC=corp,DC=example,DC=com
      CRONCROW_LDAP_CREATE_USERS: "true"
      CRONCROW_LDAP_NAME: Active Directory
```

- The filter above leaves out disabled accounts. To sign in with
  `jane@corp.example.com` instead of `jane`, use `(userPrincipalName={username})`.
- `objectGUID` is binary; Croncrow writes it in its usual form
  (`3f2504e0-4f89-11d3-9a0c-0305e82c3301`).
- `memberOf` lists the groups a person is directly in, not the groups of
  those groups, nor the primary group (*Domain Users*). For **nested
  groups**, search them with Active Directory's in-chain matching rule:

  ```yaml
      CRONCROW_LDAP_GROUP_BASE: OU=Groups,DC=corp,DC=example,DC=com
      CRONCROW_LDAP_GROUP_FILTER: (member:1.2.840.113556.1.4.1941:={dn})
  ```

- Active Directory signs LDAPS with the domain controller's certificate:
  give the authority that issued it in `CRONCROW_LDAP_CA_FILE` (PEM). Port
  389 with StartTLS (`ldap://dc1.corp.example.com`) works the same.
- A wrong password counts against the account's lockout policy in Active
  Directory. Croncrow's own limits (below) keep a guesser far under usual
  lockout thresholds, but someone who knows a username can still lock it by
  trying it from Croncrow, as from any other login form of the domain.

## Accounts

The account of an entry is found in this order, with the same rules as
[single sign-on](./sso.md#who-may-sign-in):

1. The account **linked** to the entry, by its identifying attribute
   (`CRONCROW_LDAP_ID_ATTRIBUTE`): it stays the same when the person is renamed
   or moved, or when their email changes.
2. Else the account with the entry's email (`CRONCROW_LDAP_EMAIL_ATTRIBUTE`),
   **only if an admin allowed it**: in **Settings → Users**, the account's menu
   → **Allow LDAP link**. Its first LDAP sign-in links it. Having the email in
   the directory is not enough to take an account: anyone able to change
   their own `mail` attribute could otherwise sign in as someone else.
   An account an admin creates without a password is ready to be linked.
3. Else, with `CRONCROW_LDAP_CREATE_USERS=true`, a **new account** without a
   password, at the person's first sign-in.

Someone with an account and a password can also link it themselves in
**Settings → Account → *LDAP* account**: their current password, then their
directory username and password. An account linked to the directory keeps its
password if it had one; an account created by LDAP has none and signs in
through LDAP only (an admin can give it a password).

**Settings → Users** shows which accounts are linked, with the entry's display
name and DN (as a tooltip) at its last sign-in.

## Roles and teams from groups

Groups are given by their **DN**, separated by `;` (DNs hold commas). DNs are
compared without regard to case or to the spaces around `,` and `=`.

- `CRONCROW_LDAP_ADMIN_GROUPS`: their members are server **admins**.
- `CRONCROW_LDAP_MEMBER_GROUPS`: their members are **members**, whose rights
  come from their teams.
- `CRONCROW_LDAP_TEAM_GROUPS`: `<group DN>=<team>:<role>` entries, separated by
  `;`, give a role (`viewer`, `editor` or `admin`) in a team, by its name
  (case ignored). The DN ends at the last `=`, the team name at the last `:`.
  When several groups give a role in the same team, the highest wins. A team
  that does not exist is skipped, with a warning in the log.

With any of them set, **only the members of these groups may sign in**, and at
**every** sign-in:

- with admin or member groups, the role is the one the groups give (admin in
  an admin group, else member). An admin's change of the role lasts until the
  person's next sign-in;
- with team groups, the memberships the groups give are added, changed and
  **removed** with the groups. Only the memberships the directory gave are
  touched: one an admin set in Croncrow stays as it is, and the directory
  then leaves that team alone. An admin giving a directory membership
  another role makes it theirs.

Each change is recorded in the [audit log](./audit-log.md), by **LDAP**. As
with single sign-on, the owner keeps its role whatever the groups say, and the
sign-in that **links** an existing account changes nothing: the groups apply
from the next one. An account created at its first sign-in gets what its
groups give at once (with team groups, no default team).

Without any group variable, everyone the user filter finds may sign in (a new
account is then a viewer of the default team), and roles and teams are set in
Croncrow as usual. Narrow the filter to say who may sign in, e.g.
`(&(objectClass=person)(uid={username})(memberOf=cn=croncrow,ou=groups,dc=example,dc=com))`.

## Two-factor authentication

An account that has a [second factor](./two-factor.md) needs it after an LDAP
sign-in too: the directory only checks the password. An account created by
LDAP has no password and cannot set one up (setting it up asks for the
account's password), so *Require two-factor authentication* does not apply to
it, as for single sign-on accounts. Use a directory with its own second
factor (behind single sign-on) if you need one for those accounts.

## Limits

LDAP sign-ins share the limits of [password sign-ins](./security.md#accounts):
10 attempts per 15 minutes per client address, counting both kinds; per
address and username; and the per-username backoff (1 s after a failure,
doubling to 15 minutes, 100 failures a day), which a browser that signed in
to the account before skips. A failure answers `401 wrong username or
password`, whether the name is unknown, matches several entries or has a
wrong password, and not sooner than 750 ms after the request, so that the
time it takes does not tell an unknown name from a wrong password. At most 8
sign-ins talk to the directory at once.

Once the password is right, the answer may say why the account cannot sign
in (no account, not in an allowed group, link needed): the person proved who
they are.

## All the variables

| Variable | Default | |
|---|---|---|
| `CRONCROW_LDAP_URL` | | `ldaps://host[:636]`, or `ldap://host[:389]` with StartTLS, always. Turns LDAP sign-in on. |
| `CRONCROW_LDAP_CA_FILE` | | PEM certificates of the authorities to trust for the directory's certificate, instead of the system's. |
| `CRONCROW_LDAP_SERVER_NAME` | the URL's host | The name the directory's certificate must hold. |
| `CRONCROW_LDAP_BIND_DN` | | The service account that searches the directory. |
| `CRONCROW_LDAP_BIND_PASSWORD` | | Its password; never logged nor returned. |
| `CRONCROW_LDAP_BIND_PASSWORD_FILE` | | Or a file holding it (a Docker or Kubernetes secret); a final newline is dropped. |
| `CRONCROW_LDAP_USER_BASE` | | Where people are searched (subtree). |
| `CRONCROW_LDAP_USER_FILTER` | `(&(objectClass=person)(uid={username}))` | Must use `{username}`. |
| `CRONCROW_LDAP_USER_DN` | | Instead of a service account and a search: the person's DN, with `{username}`, e.g. `uid={username},ou=people,dc=example,dc=com`. |
| `CRONCROW_LDAP_ID_ATTRIBUTE` | `entryUUID` | What identifies an entry for good; `objectGUID` on Active Directory. |
| `CRONCROW_LDAP_EMAIL_ATTRIBUTE` | `mail` | The account's email. |
| `CRONCROW_LDAP_NAME_ATTRIBUTE` | `cn` | The display name shown in Settings → Users. |
| `CRONCROW_LDAP_GROUP_ATTRIBUTE` | `memberOf` | The person's groups, on their entry. |
| `CRONCROW_LDAP_GROUP_BASE` | | Search the groups here instead (subtree). |
| `CRONCROW_LDAP_GROUP_FILTER` | `(member={dn})` | With the group base: `{dn}` is the person's DN, `{username}` the name typed. |
| `CRONCROW_LDAP_ADMIN_GROUPS` | | Group DNs, separated by `;`. See [Roles and teams](#roles-and-teams-from-groups). |
| `CRONCROW_LDAP_MEMBER_GROUPS` | | |
| `CRONCROW_LDAP_TEAM_GROUPS` | | `<group DN>=<team>:<viewer\|editor\|admin>`, separated by `;`. |
| `CRONCROW_LDAP_CREATE_USERS` | `false` | Create accounts at first sign-in. |
| `CRONCROW_LDAP_NAME` | `LDAP` | The form's label: "Sign in with *name*". 40 characters at most. |
| `CRONCROW_LDAP_TIMEOUT` | `10s` | For connecting, then for each operation (1s to 1m). |
| `CRONCROW_LDAP_ALLOW_LOOPBACK` | `false` | Let the directory be on this machine (`127.0.0.1`, `::1`). Private networks are always allowed; link-local and cloud metadata addresses never. |
| `CRONCROW_PASSWORD_LOGIN` | `true` | `false` turns password sign-in off (needs LDAP or single sign-on). |

The server refuses to start with an invalid value (a filter that does not
parse, a URL that is not `ldap://` or `ldaps://`, a CA file without a
certificate…), or with an `LDAP` variable without `CRONCROW_LDAP_URL`.
Croncrow only connects to the directory when someone signs in: a directory
that is down does not stop Croncrow. Every connection to the directory is checked
after DNS resolution, like Croncrow's other outgoing connections: private
networks (RFC 1918, fc00::/7, 100.64.0.0/10) are allowed, as a directory
usually is on one; this machine (loopback) only with
`CRONCROW_LDAP_ALLOW_LOOPBACK=true`, for a directory in the same host
network or a tunnel; link-local and cloud metadata addresses never.

## When it goes wrong

The login page shows a short reason; the server log says more (`docker logs
croncrow`, lines starting with `LDAP sign-in`). The directory's own messages
are never shown on the page.

| The page says | Look at |
|---|---|
| Wrong username or password | Also what is logged when the filter matches several entries (make it narrower), or no entry (test it with `ldapsearch -H <url> -D <bind DN> -W -b <user base> '<filter with the name>'`). |
| The directory can't be reached | The URL and port from the container; the certificate (`CRONCROW_LDAP_CA_FILE`, `CRONCROW_LDAP_SERVER_NAME`); StartTLS on `ldap://`; the service account's DN and password; an entry without the identifying attribute. |
| A Croncrow account already uses this email | Allow the link in Settings → Users, or link it from Settings → Account. |
| No account | Create the account, or turn on `CRONCROW_LDAP_CREATE_USERS`. |
| Not allowed | The groups: the DNs in the variables, and what `memberOf` (or the group search) gives for the person. |
| No email address | The entry's `mail` (or `CRONCROW_LDAP_EMAIL_ATTRIBUTE`). |

## Security

- **TLS only**, TLS 1.2 or later, with the certificate checked against the
  system's authorities or `CRONCROW_LDAP_CA_FILE`, and the server name. After
  StartTLS, anything the server sent in clear before the handshake ends the
  connection.
- **Escaping**: the username is escaped wherever it goes, as RFC 4515 says in
  filters (`*`, `(`, `)`, `\`, NUL, control characters and every non-ASCII
  byte become `\XX`) and as RFC 4514 says in a DN template. The person's DN is
  escaped too in the group filter. A name such as `*)(uid=*` is searched as
  that very name: it cannot change what the filter tests. Names longer than
  256 bytes, or holding control characters, are refused without asking the
  directory.
- **Searches**: aliases are never dereferenced, the user search wants exactly
  one entry, the group search at most 1,000, with time limits; referrals to
  other servers are ignored.
- **What the directory sends** is read with bounded sizes (1 MB a message,
  32 levels of nesting); a malformed answer ends the sign-in. The LDAP client
  is Croncrow's own, small, and fuzz-tested; it speaks simple bind, search,
  StartTLS and unbind, nothing else.
- **Secrets**: the service account's password is never logged nor returned;
  the person's password is only sent to the directory, in the bind, and never
  kept. An empty password never reaches the directory.
- **What is stored**: for each linked account, the entry's identifying value,
  and its DN and display name at the last sign-in; for an account an admin
  allowed to link, the email it may link with; for each team membership, whether
  the directory gave it.

### Not checked against every directory

Croncrow's tests use a directory written for them, which speaks the same
protocol; real directories differ in details. What Croncrow assumes:

- Active Directory's `objectGUID` is 16 bytes, written in the usual
  mixed-endian form; another binary identifier is written in hexadecimal.
- A person in more than 1,500 groups gets only part of `memberOf` from Active
  Directory (a ranged answer): Croncrow uses that part;
  a group it misses can only give fewer rights, never more. Use the group
  search for such accounts.
- Group DNs compare without regard to case, as `cn`, `ou` and `dc` values do
  in usual schemas.
- No paging control is used: a group search beyond the directory's own size
  limit (often 1,000) keeps the groups received.
