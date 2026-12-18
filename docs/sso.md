---
description: Sign in to Croncrow with your identity provider through OpenID Connect, with copy-paste setups for Authelia and Authentik, notes for Keycloak and Pocket ID, roles from groups, and the security details.
---

# Single sign-on

Croncrow can let people sign in with the identity provider you already run
(Authelia, Authentik, Keycloak, Pocket ID, or any OpenID Connect provider),
next to passwords or instead of them. It is off until you set
`CRONCROW_OIDC_ISSUER`.

## What you need

- Croncrow's **public URL** (`CRONCROW_PUBLIC_URL`, or **Settings → Public
  URL**), e.g. `https://croncrow.example.com`. The provider sends people back
  to `<public URL>/api/oidc/callback`: that is the **redirect URI** to
  register on the provider. Without a public URL, the sign-in button answers
  "unavailable" and the log says why; Croncrow never builds the redirect URI
  from the request's `Host` header.
- A **client** on the provider, confidential (with a secret), using the
  authorization code flow, with PKCE S256 if the provider asks, and an
  asymmetric signing key (RS256 or ES256).
- The provider's **issuer URL**, exactly as its discovery document
  (`<issuer>/.well-known/openid-configuration`) gives it, trailing slash
  included when it has one.

The Croncrow side is always the same, give or take the issuer:

```yaml
services:
  croncrow:
    environment:
      CRONCROW_PUBLIC_URL: https://croncrow.example.com
      CRONCROW_OIDC_ISSUER: https://auth.example.com
      CRONCROW_OIDC_CLIENT_ID: croncrow
      CRONCROW_OIDC_CLIENT_SECRET: ${CRONCROW_OIDC_CLIENT_SECRET}  # from an .env file
      CRONCROW_OIDC_NAME: Authelia        # the button says "Sign in with Authelia"
```

Croncrow reaches the provider at startup only when someone first signs in, so
a provider that is down does not stop Croncrow. A provider with a certificate
from your own authority: mount the authority's certificate into the container
and point `SSL_CERT_FILE` at it.

## Authelia

In Authelia's `configuration.yml` (4.38 or later), add the client. Store the
**hash** of the secret in Authelia and the secret itself in Croncrow's
environment; `authelia crypto hash generate pbkdf2 --variant sha512 --random
--random.length 72 --random.charset rfc3986` prints both.

```yaml
identity_providers:
  oidc:
    # hmac_secret and jwks as for your other clients
    claims_policies:
      croncrow:
        # Put these in the ID token, not only in the userinfo answer.
        id_token: ['email', 'email_verified', 'groups']
    clients:
      - client_id: 'croncrow'
        client_name: 'Croncrow'
        client_secret: '$pbkdf2-sha512$310000$...'   # the hash
        public: false
        authorization_policy: 'two_factor'
        require_pkce: true
        pkce_challenge_method: 'S256'
        redirect_uris:
          - 'https://croncrow.example.com/api/oidc/callback'
        scopes: ['openid', 'email', 'profile', 'groups']
        claims_policy: 'croncrow'
        response_types: ['code']
        grant_types: ['authorization_code']
        token_endpoint_auth_method: 'client_secret_basic'
```

```sh
CRONCROW_OIDC_ISSUER=https://auth.example.com
CRONCROW_OIDC_CLIENT_ID=croncrow
CRONCROW_OIDC_CLIENT_SECRET=<the secret, not the hash>
CRONCROW_OIDC_NAME=Authelia
```

Without the claims policy, Croncrow reads the missing claims from the
userinfo endpoint instead (see [what is trusted](#what-croncrow-trusts)).

## Authentik

1. **Applications → Providers → Create**, **OAuth2/OpenID Provider**:
   - Client type: **Confidential**. Note the client ID and secret.
   - Redirect URIs: `Strict`, `https://croncrow.example.com/api/oidc/callback`.
   - Signing key: pick a certificate (for example *authentik Self-signed
     Certificate*). Without one, Authentik signs with the client secret
     (HS256), which Croncrow refuses.
   - Scopes: the default `openid`, `email` and `profile` mappings (the
     `profile` one carries the `groups` claim).
2. **Applications → Applications → Create**: name it Croncrow, slug
   `croncrow`, provider: the one above. Bind users or groups to it to choose
   who may use it.
3. Check the **Preview** tab of the provider: the ID token must have
   `"email_verified": true`. If your users' emails show as not verified,
   create a scope mapping (**Customization → Property Mappings**, scope name
   `email`) with
   `return {"email": request.user.email, "email_verified": True}` and use it
   in place of the default `email` mapping: only do this if your users cannot
   change their own email in Authentik.

```sh
CRONCROW_OIDC_ISSUER=https://authentik.example.com/application/o/croncrow/
CRONCROW_OIDC_CLIENT_ID=<client ID>
CRONCROW_OIDC_CLIENT_SECRET=<client secret>
CRONCROW_OIDC_NAME=Authentik
```

The issuer ends with the application's slug **and a slash**.

## Keycloak

Create an OpenID Connect client in your realm with **Client authentication**
on and **Standard flow** only, the redirect URI above as a valid redirect URI,
and, under **Advanced**, PKCE method `S256`. For roles from groups, add a
**Group Membership** mapper (claim name `groups`, *Full group path* off,
added to the ID token). Users need a verified email (*Email verified* on their
profile). The issuer is `https://keycloak.example.com/realms/<realm>`.

## Pocket ID

Create an OIDC client with the callback URL above (PKCE can stay on). Pocket
ID sends `groups` when the `groups` scope is asked for, which Croncrow does
by itself when admin or viewer groups are set. Mark emails as verified in
Pocket ID, or users' sign-ins answer "email not verified". The issuer is
Pocket ID's own URL, e.g. `https://id.example.com`.

## Who may sign in

By default single sign-on only signs people in to **accounts that exist**.
How an account gets linked to an identity at the provider decides who gets
in; holding an account's email at the provider is never enough on its own.

- An account an admin **creates without a password** (**Settings → Users →
  Add a user**, password left empty) is linked at its first single sign-on
  with that very email, verified by the provider. If its email changes
  first, or an admin gives it a password, it no longer links on its own: an
  admin allows the link again (below).
- An account **with a password** links only when:
  - its owner asks: signed in with the password, **Settings → Account →
    Single sign-on**, the current password again, then signing in at the
    provider in the same browser; or
  - an admin allows it: **Settings → Users →** the account's menu **→ Allow
    single sign-on link**; the next single sign-on with the account's
    verified email links it.

  Until then, a single sign-on with its email answers "an account already
  uses this email".
- Once linked, the account is found by the identity (issuer and subject),
  not by its email: changing the email at the provider changes nothing, and
  someone who gets that email later at the provider does not get the account.
  One identity links to one account. An admin can unlink an account from its
  menu, and a user with a password can unlink their own.
- With `CRONCROW_OIDC_CREATE_USERS=true`, someone without an account gets one
  at their first sign-in, linked at once, without a password. This needs a
  verified email and at least one of the restrictions below, so that not
  everybody the provider knows gets an account.

Restrictions, checked at every sign-in:

| Variable | Effect |
|---|---|
| `CRONCROW_OIDC_ALLOWED_EMAILS` | Comma-separated emails that may sign in. |
| `CRONCROW_OIDC_ALLOWED_DOMAINS` | Comma-separated domains whose emails may sign in (`example.com`, not its subdomains). |
| `CRONCROW_OIDC_ADMIN_GROUPS`, `CRONCROW_OIDC_VIEWER_GROUPS` | Comma-separated groups. When either is set, only members of one of these groups may sign in. |

With emails or domains, the email must be verified, even for a linked
account. When both an email rule and groups are set, both must pass.

The **owner** (the account created at setup) may always sign in through
single sign-on once linked, whatever these rules say.

## Roles from groups

With `CRONCROW_OIDC_ADMIN_GROUPS` or `CRONCROW_OIDC_VIEWER_GROUPS` set, the
role follows the groups at **every** sign-in: a member of an admin group is an
admin, a member of a viewer group only is a viewer, and someone in none of
them is refused. Changing someone's role in Croncrow lasts until their next
sign-in. Two exceptions:

- the owner stays an admin, whatever the groups say;
- the sign-in that **links** an existing account keeps its role: the groups
  apply from the next sign-in. An account created at its first sign-in gets
  the role of its groups.

The groups are read from the `groups` claim, or the one
`CRONCROW_OIDC_GROUPS_CLAIM` names (a list of names, or one name). Group names
are compared exactly, case included. The `groups` scope is asked for when
groups are set and `CRONCROW_OIDC_SCOPES` is not.

Without groups, an account created at first sign-in is a viewer, and roles
are changed in **Settings → Users** as usual.

## Turning passwords off

`CRONCROW_PASSWORD_LOGIN=false` hides the password form and refuses password
sign-ins (`403`); it needs single sign-on. **Link the owner account first**
(Settings → Account → Single sign-on), or nobody may be able to sign in as an
admin. On a fresh server, the setup still asks for a password: link single
sign-on right after, while still signed in.

If the provider is down or misconfigured and nobody can sign in, set
`CRONCROW_PASSWORD_LOGIN=true` (or remove it) and restart Croncrow: passwords
work again. Accounts created by single sign-on have no password; an admin can
give them one in Settings → Users.

## All the variables

| Variable | Default | |
|---|---|---|
| `CRONCROW_OIDC_ISSUER` | | The provider's issuer URL; turns single sign-on on. `https://` (or `http://` on localhost). |
| `CRONCROW_OIDC_CLIENT_ID` | | Required with the issuer. |
| `CRONCROW_OIDC_CLIENT_SECRET` | | The client secret; never logged nor returned. Empty for a public client (PKCE only). |
| `CRONCROW_OIDC_NAME` | `SSO` | The button's label: "Sign in with *name*". 40 characters at most. |
| `CRONCROW_OIDC_SCOPES` | `openid email profile` (+ `groups`) | Space or comma separated; `openid` is always asked for. |
| `CRONCROW_OIDC_ALLOWED_EMAILS` | | See [Who may sign in](#who-may-sign-in). |
| `CRONCROW_OIDC_ALLOWED_DOMAINS` | | |
| `CRONCROW_OIDC_GROUPS_CLAIM` | `groups` | The claim listing the user's groups. |
| `CRONCROW_OIDC_ADMIN_GROUPS` | | See [Roles from groups](#roles-from-groups). |
| `CRONCROW_OIDC_VIEWER_GROUPS` | | |
| `CRONCROW_OIDC_CREATE_USERS` | `false` | Create accounts at first sign-in; needs a restriction. |
| `CRONCROW_PASSWORD_LOGIN` | `true` | `false` turns password sign-in off (needs single sign-on). |

The server refuses to start with an invalid value, an `OIDC` variable without
the issuer, or `CRONCROW_PASSWORD_LOGIN=false` without single sign-on.

## When it goes wrong

The login page shows a short reason; the server log says more (`docker logs
croncrow`, lines starting with `single sign-on`). The provider's own error text
is never shown.

| The page says | Look at |
|---|---|
| Unavailable | The public URL is set; Croncrow can reach the issuer (`curl <issuer>/.well-known/openid-configuration` from the container); the issuer is exactly the one of the discovery document. |
| Took too long or another browser | The sign-in must end in the browser that started it, within 10 minutes; cookies must not be blocked. |
| The answer couldn't be verified | The redirect URI and client secret on both sides; the signing key (not HS256); the server clocks (one minute of difference is allowed). |
| Email not verified | The provider must send `email_verified: true`, in the ID token or in userinfo for the same email. |
| An account already uses this email | Link it from its Settings, or have an admin allow the link. |
| No account | Create the account, or turn on `CRONCROW_OIDC_CREATE_USERS` with a restriction. |
| Not allowed | The allowed emails, domains and groups. |

## Security

- **Authorization code flow with PKCE** (S256): the code is useless without the
  verifier, which never leaves the server.
- **State and nonce**: random, single-use, valid 10 minutes, kept in the
  server's memory (a restart cancels the sign-ins in progress). Each sign-in
  is **bound to the browser** that started it: a random value in an HttpOnly,
  SameSite=Lax cookie (`croncrow_oidc`, path `/api/oidc/`), whose hash is kept
  with the state and compared in constant time. A link sent to someone else,
  or a code injected into another browser, is refused.
- **The ID token is verified** with [go-oidc](https://github.com/coreos/go-oidc):
  signature against the provider's published keys (fetched again when a token
  names a key Croncrow does not know, for key rotation), issuer, audience,
  expiry; then by Croncrow: the nonce, the authorized party when there are
  several audiences, an issue time within this sign-in, and the access token
  hash when present.
- **What Croncrow trusts**: see below.
- **Sessions**: a successful single sign-on opens the same session as a
  password (HttpOnly cookie, CSRF token, device cookie), and records the
  sign-in time.
- **Redirects** after sign-in go to a path of Croncrow only; errors come back
  as a short code.
- **Rate limits**: 30 starts and returns per 15 minutes per client address.
- **What is stored**: for each linked account, the issuer and subject of its
  identity; for an account an admin allowed to link, the email it may link
  with. No provider token is kept: the access token is only used, once, to
  ask for userinfo when the ID token lacks a claim.

### What Croncrow trusts

The email, whether it is verified, and the groups come from the **ID token**.
A claim the ID token lacks is read from the provider's userinfo endpoint,
with the access token of the same sign-in, only when it answers for the same
subject, and never in place of an ID token claim. The email and
`email_verified` go together: userinfo's `email_verified` only counts for the
email the ID token gives (or for its own email when the ID token has none).
An email is trusted only when `email_verified` is true; it is only used to
link an account an admin allowed, to create one, and for the allowed emails
and domains.
