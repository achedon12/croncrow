---
description: Provision Croncrow accounts and team memberships from Okta, Microsoft Entra ID, Authentik or Keycloak with SCIM 2.0, through a dedicated token, with the exact rules for admins and deactivation.
---

# Provisioning (SCIM)

With SCIM 2.0, your identity provider creates, updates and deactivates
Croncrow accounts itself, and its groups give team memberships. People still
sign in through [single sign-on](./sso.md) or [LDAP](./ldap.md): SCIM only
keeps the list of accounts in step with the directory.

SCIM is **off** until an admin creates a SCIM token in **Settings →
Provisioning** (or the server has `CRONCROW_SCIM_TOKEN`). While it is off,
every `/scim/v2` route answers `404`.

## Setting it up

1. Sign in as a server admin and open **Settings → Provisioning**.
2. **Create a SCIM token**, named after the provider. The page shows the
   **SCIM base URL** (`https://croncrow.example.com/scim/v2`) and the token
   (`ccscim_…`), once: only its hash is kept.
3. In the provider, give that base URL and the token as a **Bearer** token
   (Okta and Entra ID call it the "secret token"), then assign people and
   push groups.
4. Back in **Group mappings**, map each provider group to a team and a role
   (`viewer`, `editor` or `admin` of the team). Optionally name an
   **admin group** (see [Server admins](#server-admins)).

The base URL is built from `CRONCROW_PUBLIC_URL`: set it to the address the
provider reaches. Behind a reverse proxy, `/scim/v2/` must be passed through.

### Okta

1. **Applications → Create App Integration → SAML 2.0** or **OIDC**, or the
   app you already use for single sign-on, then **General → Provisioning:
   SCIM**.
2. **Provisioning → Integration**: SCIM connector base URL = the base URL,
   unique identifier field = `userName`, supported actions **Push New Users**,
   **Push Profile Updates** and **Push Groups**, authentication mode **HTTP
   Header**, the token as **Bearer**. **Test Connector Configuration**.
3. **Provisioning → To App**: enable **Create Users**, **Update User
   Attributes** and **Deactivate Users**.
4. **Push Groups**: push the groups you map in Croncrow.

Okta sends `PATCH` operations without a `path` (`{"op":"replace","value":
{"active":false}}`) and `PUT` for profile changes: both are understood.

### Microsoft Entra ID

1. **Enterprise applications → New application → Create your own
   application** (non-gallery), then **Provisioning → Get started**, mode
   **Automatic**.
2. **Tenant URL** = the base URL, **Secret Token** = the token. **Test
   Connection**, then save.
3. **Mappings**: keep **Provision Microsoft Entra ID Users** and **Groups**.
   `userName` maps to `userPrincipalName` by default; map `emails[type eq
   "work"].value` to `mail` when the two differ: the account's email is the
   work email, else `userName` when it is an email.
4. **Users and groups**: assign the people and groups, then **Start
   provisioning**. Entra ID syncs every 40 minutes.

Entra ID sends booleans as strings (`"value": "False"`) and paths such as
`emails[type eq "work"].value` and `name.givenName`: both are understood.

### Authentik

1. **Applications → Providers → Create → SCIM Provider**: URL = the base URL,
   token = the token.
2. Under **User filtering**, choose the group of people to provision, or
   leave it empty for everyone.
3. Attach the provider to your Croncrow application as a **backchannel
   provider**. Authentik syncs on changes and every hour; **Run sync again**
   forces one.

### Keycloak

Keycloak has no built-in SCIM client: install a SCIM extension (for example
the community `scim-for-keycloak` or Keycloak's SCIM event listener) and give
it the base URL and the token as a Bearer token. Map the realm groups you
push in Croncrow. Keycloak extensions usually send `PUT` for profile changes
and `PATCH` with `members` paths for groups.

## What is provisioned

| SCIM | Croncrow |
|---|---|
| User `userName` | the account's sign-in name; also its email when no work email is given |
| User `emails` (primary, else `work`, else the first) | the account's email, compared without case |
| User `active` | `false` disables the account, `true` enables it again |
| User `name`, `displayName`, `externalId` | kept and shown, nothing more |
| Group `displayName`, `externalId`, `members` | team memberships through the [group mappings](#group-mappings) |

Other attributes are accepted and ignored. A user whose email matches an
existing account **links to it** rather than creating a new one (the
provider is the authority for that email); otherwise a **member** account is
created with no team and **no password**.

### Group mappings

A mapping names a group (its `displayName` without case, its `externalId` or
its SCIM `id`), a team and a team role. A member of several mapped groups
gets the highest role per team. Memberships given by SCIM are marked as such
(**SCIM** in the team's members); they change and go with the groups.
A membership an admin set by hand, or one LDAP gave, is **never** changed or
removed by SCIM.

### Server admins

The exact rule:

- **Without an admin group** (the default), SCIM never changes anyone's
  server role: new accounts are members, existing ones keep their role. SCIM
  also cannot disable, delete or change the email of a server admin (`403`).
- **With an admin group** (`CRONCROW_SCIM_ADMIN_GROUP`, or the field in
  **Settings → Provisioning**), that group decides the role of every
  provisioned account: its members become server admins, and provisioned
  admins who are not in it become members. The account is then managed like
  any other, admin or not.
- **The owner** (the account created at setup) always stays an admin, and is
  never disabled, deleted or given another email through SCIM.

Saving an admin group applies it at once to every provisioned account.

## Deactivation

`active: false` (or `DELETE` on a user who existed before SCIM) **disables**
the account:

- every sign-in is refused: password, single sign-on, LDAP;
- its sessions end at once;
- its API tokens answer `401`, its calendar subscriptions `404`, and it gets
  no notification nor web push.

Its data, tokens and subscriptions stay, and come back when the provider
sends `active: true`. `DELETE` on an account SCIM created removes it.

An admin can also disable or enable any account but the owner from
**Settings → Users**. An account an admin disabled stays disabled whatever
the provider says, until an admin enables it again.

## Sign-in

A SCIM account has no password. It signs in through single sign-on or LDAP,
whose first sign-in with the same verified email links it, or with a
password an admin sets in **Settings → Users**.

## The API

Croncrow implements the parts of [RFC 7643](https://www.rfc-editor.org/rfc/rfc7643)
and [RFC 7644](https://www.rfc-editor.org/rfc/rfc7644) providers use:

| Method | Path | |
|---|---|---|
| GET | `/scim/v2/ServiceProviderConfig`, `/ResourceTypes`, `/Schemas` | discovery |
| GET, POST | `/scim/v2/Users` | list (filter, paging), create |
| GET, PUT, PATCH, DELETE | `/scim/v2/Users/{id}` | |
| GET, POST | `/scim/v2/Groups` | list, create |
| GET, PUT, PATCH, DELETE | `/scim/v2/Groups/{id}` | |

- **Authentication**: only a SCIM token as `Authorization: Bearer`. A
  session cookie or a normal API token is refused (`401`).
- **Filters**: `attribute eq "value"` on `userName`, `externalId`,
  `emails.value` (Users) and `displayName`, `externalId` (Groups), 256
  characters at most. Anything else (`and`, `or`, `co`, `sw`…) answers `400`
  with `scimType: invalidFilter`.
- **Paging**: `startIndex` (from 1) and `count`, 100 by default, 200 at most.
- **Not supported**: `/Bulk`, `/Me`, sorting, `ETag`s, changing a password.
- **Errors** use the SCIM error schema
  (`urn:ietf:params:scim:api:messages:2.0:Error`), with `status` and, where it
  applies, `scimType`.

### Limits

| | |
|---|---|
| SCIM tokens | 5 per server (plus the one of `CRONCROW_SCIM_TOKEN`) |
| Requests | 300 at once then 10 per second, per address |
| Request body | 1 MB, 100 `PATCH` operations |
| Text values | 256 characters, 20 emails per user |
| Groups | 500, with 1000 members each |
| Group mappings | 100 |
| Accounts | 200 per server, those created by SCIM included |

Every change is in the [audit log](./audit-log.md), made by **SCIM**.

## Settings

| Variable | Default | |
|---|---|---|
| `CRONCROW_SCIM_ENABLED` | `true` | `false` turns SCIM off whatever the tokens. |
| `CRONCROW_SCIM_TOKEN` | | A token set on the server (32 to 128 characters, no spaces), next to those created in the interface. |
| `CRONCROW_SCIM_ADMIN_GROUP` | | The admin group; set here, it cannot be changed in the interface. |

The group mappings are not part of [configuration as code](./config-as-code.md),
like the other sign-in settings.
