# Optional authentication

This package is the control-plane authorization boundary. It is independent of DNS UDP/TCP resolution. Sign-in is optional; the management UI may bind to any interface with or without it. Choose at most one of the two methods below.

## Password

Set `QUILLDNS_PASSWORD` to require a single shared password. The console's own `/login` page asks for it and posts it as JSON to `POST /auth/login`; a correct password creates the same opaque, HttpOnly, SameSite=Lax session cookie as OIDC, lasting seven days. Cookies are Secure when the request arrived over HTTPS, directly or via a proxy that sets `X-Forwarded-Proto: https`. Each wrong password is delayed by one second and checks are serialized, which keeps guessing slow. The password is compared by SHA-256 digest in constant time and never logged. Sessions are in memory only. Signed out, page loads go to `/login?next=<page>` and API calls (including `/metrics`) get a JSON 401, which sends the console back to sign in. The sign-in page and the console's static assets (`/assets/`, `/brand/`) are served without a session; they hold no data.

## OpenID Connect

When all OIDC settings are configured, QuillDNS discovers the identity provider, uses Authorization Code + PKCE (S256), validates ID tokens including issuer/audience/nonce, and creates an opaque, HttpOnly, SameSite=Lax browser session with an eight-hour expiration. Cookies are Secure on HTTPS. Session secrets are stored only as SHA-256 digests in memory. Login state and sessions expire and are never written to disk.

For OIDC, terminate HTTPS at a trusted reverse proxy. The public URL must match the externally visible HTTPS hostname.

Set all four environment variables: `QUILLDNS_OIDC_ISSUER`, `QUILLDNS_OIDC_CLIENT_ID`, `QUILLDNS_OIDC_CLIENT_SECRET`, and `QUILLDNS_PUBLIC_URL`. Set `QUILLDNS_OIDC_ALLOWED_EMAILS` to a comma-separated, explicitly permitted list if your provider has other users. If the allowlist is empty, any identity accepted by the configured provider can sign in.

**Known limitations:** Sessions are in-memory and are lost on restart; a restart requires login again. There is no RBAC, refresh-token persistence, session management UI, or external authorization policy. A trusted reverse proxy must enforce HTTPS and route the correct Host header. Keep the management endpoint private until deployment-specific security review is complete.
