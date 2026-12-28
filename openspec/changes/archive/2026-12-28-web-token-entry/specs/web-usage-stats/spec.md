## MODIFIED Requirements

### Requirement: dashboard access is protected by a token
The dashboard MUST NOT be readable without a secret token.

The token MUST be 32 bytes of cryptographically random data rendered as lowercase hex, and MUST be stored in `~/.cc-launcher/web-token` with file mode `0600`. The daemon MUST generate the token on first start when the file does not exist, and MUST write it atomically (temporary file plus rename).

Access MUST be established as follows:

1. A client requests `GET /ui?token=<token>`.
2. The server compares the supplied token against the stored token in constant time.
3. On a match, the server sets a session cookie and responds with a redirect to `/ui` with the query string removed.
4. Subsequent requests authenticate with the session cookie alone.

The session cookie MUST be `HttpOnly` and `SameSite=Lax`, MUST be scoped to the site path, and MUST carry an expiry. Its value MUST be a signed timestamp (an HMAC over the issuance time, keyed by the token) and MUST NOT contain the token itself in plaintext.

Rotating the token MUST invalidate every session cookie previously issued, because the cookie's signature is keyed by the token.

Unauthenticated requests MUST be rejected: the dashboard page and its static assets MUST respond `401` with a minimal HTML page explaining that a token is required and pointing at the command that prints the access URL; the JSON endpoint MUST respond `401` with a JSON error object.

The HTML page MUST offer a token entry form — a text input and a submit button — so that a user whose session has expired can enter the token and regain access without returning to the terminal. Submitting the form MUST use the same `GET /ui?token=<token>` access path. When the submitted token does not match, the page MUST state that the token is incorrect, MUST NOT set a session cookie, and MUST NOT leave the submitted token in the address bar or browser history. When the submitted token matches, the response MUST be the same redirect and session cookie as the URL access path.

#### Scenario: a token file is created on first start
- **WHEN** the daemon starts and `~/.cc-launcher/web-token` does not exist
- **THEN** the daemon creates it containing 64 lowercase hex characters, with file mode `0600`

#### Scenario: the token file is not regenerated on later starts
- **WHEN** the daemon starts and `~/.cc-launcher/web-token` already exists
- **THEN** the existing token is preserved byte-for-byte

#### Scenario: a valid token grants access and is then removed from the URL
- **WHEN** a client requests `GET /ui?token=<correct token>`
- **THEN** the response is a redirect to `/ui` without the token, and it sets a session cookie

#### Scenario: the session cookie authenticates later requests
- **WHEN** a client that obtained a session cookie requests `GET /api/stats` without any token parameter
- **THEN** the request is served with `200` and the JSON payload

#### Scenario: an invalid token is rejected
- **WHEN** a client requests `GET /ui?token=<wrong token>`
- **THEN** the response status is `401` and no session cookie is set

#### Scenario: a request without token or cookie is rejected
- **WHEN** a client requests `GET /api/stats` with neither a token parameter nor a session cookie
- **THEN** the response status is `401` and the body is a JSON object carrying an `error` field

#### Scenario: rotating the token invalidates existing sessions
- **WHEN** the user rotates the token and a client still holds a session cookie issued under the old token
- **THEN** the client's next request is rejected with `401`

#### Scenario: the token file is not world-readable
- **WHEN** the token file exists
- **THEN** its file mode is `0600` (readable and writable by the owner only)

#### Scenario: the unauthorized page offers a token entry form
- **WHEN** a client requests `GET /ui` without a valid session cookie or token
- **THEN** the response is `401` and the HTML page carries a text input named `token` and a submit button that submits to `/ui`

#### Scenario: submitting the correct token on the unauthorized page grants access
- **WHEN** the user enters the correct token into the form on the unauthorized page and submits it
- **THEN** the response is the redirect to `/ui` with a session cookie set, and the dashboard loads

#### Scenario: submitting a wrong token shows an error on the page
- **WHEN** the user enters a wrong token into the form on the unauthorized page and submits it
- **THEN** the response is `401` with no session cookie, the page states that the token is incorrect, and the submitted token is removed from the address bar

### Requirement: ccl web is the entry point to the dashboard
The `ccl` CLI MUST provide a `web` subcommand that gives the user access to the dashboard.

- `ccl web` MUST ensure the daemon is running (starting it if it is not), then print the dashboard URL including the token. The printed URLs MUST include a loopback address and at least one LAN-reachable address.
- `ccl web` MUST print **at most five** dashboard URLs discovered from the machine's own network interfaces, counting the loopback address among them. The loopback address MUST always be printed and MUST NOT be displaced by additional interface addresses.
- `ccl web` MUST NOT print an address belonging to a container or virtual bridge interface — Docker bridges, container veth pairs, CNI and flannel bridges, libvirt / VMware / VirtualBox host bridges, and the Windows virtual adapters used by WSL and Hyper-V. Addresses belonging to physical interfaces, and to VPN or tunnel interfaces including WireGuard, MUST be printed.
- `ccl web --host HOST` MUST print one additional dashboard URL for each `HOST` given, carrying the same token and the daemon's port. The additional URLs MUST be printed in addition to the discovered ones and MUST NOT be subject to the five-URL limit. The flag MUST be repeatable.
- `ccl web --host HOST` MUST accept only a bare host name or an IPv4 address. A value carrying a scheme, a port, a path, userinfo or whitespace MUST be rejected with a usage error before any dashboard URL is printed.
- `ccl web --host HOST` MUST NOT print an additional URL whose host equals the host of an already printed URL.
- `ccl web --rotate` MUST regenerate the token, and MUST state that previously issued URLs and sessions are no longer valid.
- `ccl web --open` MUST open the dashboard URL in the system's default browser. When `--host` was given, it MUST open the URL of the first `--host` value; otherwise it MUST open the loopback URL.
- `ccl web` MUST also print the access token on a line of its own — carrying the token value only — so that the user can copy it directly, for example to paste it into the token form of the dashboard. `ccl web --rotate` MUST print the new token the same way.

`ccl serve --status` MUST also report the dashboard URL.

The `ccl web` command MUST NOT require the daemon to be running in order to print the URL or to rotate the token.

#### Scenario: ccl web prints the dashboard URL
- **WHEN** the user runs `ccl web` and the daemon is running
- **THEN** stdout contains a URL on the daemon's port whose query string carries the token

#### Scenario: ccl web prints one URL per reachable network interface
- **WHEN** the user runs `ccl web` on a machine whose network interfaces carry several distinct IPv4 addresses
- **THEN** stdout contains a dashboard URL for each of those addresses, plus one for the loopback address

#### Scenario: the printed URLs are capped
- **WHEN** the user runs `ccl web` on a machine with more than four reachable IPv4 addresses
- **THEN** stdout contains at most five dashboard URLs, one of which is the loopback address

#### Scenario: container and virtual bridge addresses are not printed
- **WHEN** the user runs `ccl web` on a machine that has a container bridge or a WSL / Hyper-V virtual adapter alongside a physical adapter
- **THEN** stdout contains no dashboard URL for the container bridge or the virtual adapter, and does contain one for the physical adapter

#### Scenario: an explicit host adds a URL beyond the cap
- **WHEN** the user runs `ccl web --host dashboard.example.com` on a machine that already reaches the five-URL cap
- **THEN** stdout contains the dashboard URL for `dashboard.example.com` in addition to the five discovered URLs

#### Scenario: several explicit hosts are all printed
- **WHEN** the user runs `ccl web --host a.example.com --host b.example.com`
- **THEN** stdout contains a dashboard URL for both `a.example.com` and `b.example.com`

#### Scenario: an explicit host carrying a scheme is rejected
- **WHEN** the user runs `ccl web --host https://dashboard.example.com`
- **THEN** the command fails with a usage error naming the offending value, and prints no dashboard URL

#### Scenario: an explicit host carrying a port is rejected
- **WHEN** the user runs `ccl web --host dashboard.example.com:8443`
- **THEN** the command fails with a usage error naming the offending value, and prints no dashboard URL

#### Scenario: an explicit host that repeats a discovered address is not printed twice
- **WHEN** the user runs `ccl web --host 127.0.0.1`
- **THEN** stdout contains the loopback dashboard URL exactly once

#### Scenario: ccl web starts the daemon when it is not running
- **WHEN** the user runs `ccl web` and the daemon's port is not reachable
- **THEN** the daemon is started and becomes reachable before the URL is printed

#### Scenario: ccl web works without a running daemon
- **WHEN** the user runs `ccl web` and the daemon cannot be started
- **THEN** the URL is still printed (with the token), and the failure to start the daemon is reported

#### Scenario: rotating the token invalidates the old URL
- **WHEN** the user runs `ccl web --rotate`
- **THEN** the stored token changes, and the output states that the previously issued URL and its sessions are no longer valid

#### Scenario: ccl web --open launches a browser
- **WHEN** the user runs `ccl web --open`
- **THEN** the system browser is invoked with the dashboard URL

#### Scenario: ccl web --open follows the first explicit host
- **WHEN** the user runs `ccl web --open --host dashboard.example.com`
- **THEN** the system browser is invoked with the URL for `dashboard.example.com` rather than the loopback URL

#### Scenario: serve --status reports the dashboard URL
- **WHEN** the user runs `ccl serve --status`
- **THEN** stdout includes the dashboard URL

#### Scenario: ccl web prints the token on its own line
- **WHEN** the user runs `ccl web`
- **THEN** stdout contains a line that holds only the access token, and the same line is printed after `ccl web --rotate` with the rotated token
