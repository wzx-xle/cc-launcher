## MODIFIED Requirements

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
