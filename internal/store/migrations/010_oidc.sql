-- Single sign-on: the OpenID Connect identity an account is linked to, its
-- provider (issuer) and its subject there. One identity, one account.
-- oidc_link_email, when it equals the account's email, lets the first
-- single sign-on with that verified email link the account: an admin set
-- it, by creating the account without a password or by allowing the link.
ALTER TABLE users ADD COLUMN oidc_issuer TEXT;
ALTER TABLE users ADD COLUMN oidc_subject TEXT;
ALTER TABLE users ADD COLUMN oidc_link_email TEXT;
CREATE UNIQUE INDEX users_oidc_identity ON users (oidc_issuer, oidc_subject) WHERE oidc_subject IS NOT NULL;
