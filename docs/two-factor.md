# Two-factor authentication

Accounts that sign in with a password can ask for a second proof at every
sign-in: a code from an **authenticator app** on a phone, or a **passkey**
(a security key such as a YubiKey, or the fingerprint, face or PIN of a
laptop or phone). Ten **recovery codes** get you in once each if you lose
both.

Accounts that sign in through [single sign-on](./sso.md) don't use it: their
identity provider handles the second factor.

## Setting it up

In **Settings → Account → Two-factor authentication**:

- **Authenticator app**: *Set up*, confirm your current password, scan the
  QR code with any TOTP app (Aegis, 2FAS, Google Authenticator, 1Password,
  Bitwarden…) or type the key shown under it, then enter the code the app
  shows.
- **Passkeys**: *Add a passkey*, give it a name, confirm your password, then
  touch the key or confirm on the device when the browser asks. Add as many
  as you like (up to 20), for example a key on your keyring and one in a
  drawer.

The first method you add gives you ten recovery codes. They are shown once:
copy or download them and keep them somewhere safe, away from your phone.
*New recovery codes* replaces them all; the count left is shown in the same
place.

Passkeys belong to the address you added them from: one added through
`https://cron.example.com` doesn't work through `http://192.168.1.20:8080`.
Add them through the address you normally use, ideally the server's
[public URL](./configuration.md).

## Signing in

After the right password, Croncrow asks for a code from the app, a passkey,
or a recovery code. The second step must be done within 5 minutes, with at
most 5 wrong codes; then the sign-in starts over from the password.

If your phone's clock is off by more than about 30 seconds, codes are
refused: set the phone to automatic time.

## Requiring it

An admin can require two-factor authentication for every account that signs
in with a password: **Settings → Server → Sign-in security**. Set it up on
your own account first (the switch refuses otherwise). From then on, an
account without a second factor sees only the setup page after signing in,
until it adds one, and the last method of an account cannot be removed.

## Lost phone and codes

An admin opens **Settings → Users**, the account's menu, and *Reset
two-factor*. It removes the account's app, passkeys and recovery codes and
signs it out everywhere; the person then signs in with their password and
sets it up again. Make sure it's really them asking. The reset is in the
[audit log](./audit-log.md).

If the only admin is locked out, restore access from the server: stop it,
then with the `sqlite3` tool on a copy of the database you trust,
`UPDATE users SET totp_secret = '' WHERE email = 'you@example.com';
DELETE FROM passkeys WHERE user_id = (SELECT id FROM users WHERE email = 'you@example.com');`,
and start it again.

See the [security model](./security.md#two-factor-authentication) for what
is checked, and the [API](./api.md#setup-and-session) for the routes.
