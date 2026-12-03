## ADDED Requirements

### Requirement: ccl reports a provider whose required quota credentials are missing as having no quota interface

ccl MUST determine, before it queries a quota interface, whether the provider can supply the credentials that the selected adapter requires beyond the provider's API key, and MUST report a provider that cannot supply them as having no quota interface.

The credentials that an adapter requires MUST be declared by that adapter itself, so that a provider whose interface needs nothing beyond its API key keeps its quota even when it declares no quota configuration object. A provider that declares no quota configuration object MUST NOT be treated as lacking credentials merely for that reason.

A provider that cannot supply the required credentials MUST NOT be queried, and MUST NOT occupy a quota pool: the interface of that vendor is not asked at all, so that a provider that can never be queried does not consume the interface's quota and does not turn into a recurring failure.

The report MUST name the credential that is missing, and MUST tell the user where to provide it.

The credentials that the Volcengine Ark adapter requires MUST be taken from the provider's quota configuration object, and MUST fall back to the environment variables `VOLCENGINE_ACCESS_KEY_ID` and `VOLCENGINE_SECRET_ACCESS_KEY` when that object exists and carries neither. A provider that declares no quota configuration object at all MUST NOT read those credentials from the environment, because the environment of the launcher carries the credentials of one account, and a provider of another account would then be shown the quota of that account.

#### Scenario: a provider whose access key is missing has no quota interface
- **WHEN** a provider of the Volcengine Ark adapter carries neither an access key nor a secret key, and the environment carries no such credentials
- **THEN** ccl reports that the provider has no quota interface, names the missing access key, and makes no request to the quota interface

#### Scenario: a provider that carries half of the credential pair has no quota interface
- **WHEN** a provider of the Volcengine Ark adapter carries an access key but no secret key, or a secret key but no access key
- **THEN** ccl reports that the provider has no quota interface, names the missing half of the pair, and makes no request to the quota interface

#### Scenario: a provider that needs no extra credentials keeps its quota
- **WHEN** a provider of the MiniMax, DeepSeek or New API adapter declares no quota configuration object
- **THEN** ccl reports that the provider has a quota interface and queries it

#### Scenario: a provider with no quota configuration object does not read the credentials from the environment
- **WHEN** a provider of the Volcengine Ark adapter declares no quota configuration object and the environment carries `VOLCENGINE_ACCESS_KEY_ID` and `VOLCENGINE_SECRET_ACCESS_KEY`
- **THEN** ccl reports that the provider has no quota interface and makes no request to the quota interface

#### Scenario: the environment provides the credentials of a declared configuration
- **WHEN** a provider of the Volcengine Ark adapter declares a quota configuration object that carries neither an access key nor a secret key, and the environment carries `VOLCENGINE_ACCESS_KEY_ID` and `VOLCENGINE_SECRET_ACCESS_KEY`
- **THEN** ccl reports that the provider has a quota interface and queries it with those credentials

## MODIFIED Requirements

### Requirement: ccl authenticates a Volcengine Ark quota request with an access key

ccl MUST authenticate the quota request with a signed access key, because the interface rejects a bearer token: a request carrying the provider's API key as a bearer token is answered with a rejection of the authorization header.

ccl MUST sign the request with the version 4 signature scheme of the vendor, over the request method, the request path, the request query, the signed request headers and the request body, and MUST derive the signing key by the chain of keyed hashes over the date, the region, the service and the literal `request`.

ccl MUST include the request's date, the hash of its body and the host among the signed headers, and MUST determine the signed headers by the vendor's rule rather than by a fixed list, so that a request carrying an additional vendor-prefixed header does not leave that header unsigned.

When the access key is a temporary one, ccl MUST send the session token with the request and MUST include it among the signed headers.

ccl MUST take the access key from the provider's quota configuration, and MUST fall back to the environment variables `VOLCENGINE_ACCESS_KEY_ID` and `VOLCENGINE_SECRET_ACCESS_KEY` when that configuration carries neither.

ccl MUST NOT take the access key from the provider's `env` block, because that block is delivered to Claude Code, and an account-level access key must not reach the model, its hooks or its subprocesses.

ccl MUST NOT include the access key or its secret in an error message.

ccl MUST report a provider that carries no access key as having no quota interface rather than as a failed query, naming the missing configuration, so that the user knows which credential to provide.

A failure to authenticate MUST leave the previously recorded quota of that provider in place.

#### Scenario: the configured access key signs the request
- **WHEN** the provider's quota configuration carries an access key and a secret key
- **THEN** ccl sends the quota request with a signature computed from that access key and secret key

#### Scenario: the environment provides the access key
- **WHEN** the provider's quota configuration carries no access key and the environment carries `VOLCENGINE_ACCESS_KEY_ID` and `VOLCENGINE_SECRET_ACCESS_KEY`
- **THEN** ccl sends the quota request with a signature computed from that access key and secret key

#### Scenario: the access key is not taken from the environment block
- **WHEN** the provider's `env` block carries an access key
- **THEN** ccl does not use that value to sign the quota request

#### Scenario: the signature matches the vendor's
- **WHEN** the request is signed for access key `AKTESTKEY`, secret key `SKTESTSECRET`, date `20261127T032146Z`, body `{}` and host `ark.cn-beijing.volcengineapi.com`
- **THEN** the authorization header is `HMAC-SHA256 Credential=AKTESTKEY/20261127/cn-beijing/ark/request, SignedHeaders=content-type;host;x-content-sha256;x-date, Signature=17647640ac5545aa9c6d4990d0059db3ff19d4a098411b9381157953d62f78a5`

#### Scenario: no access key is available
- **WHEN** neither the provider's quota configuration nor the environment carries an access key
- **THEN** ccl reports that the provider has no quota interface, names the missing access key, keeps the previously recorded quota, and makes no request to the quota interface

#### Scenario: half of the credential pair is available
- **WHEN** the provider's quota configuration carries an access key but no secret key, or a secret key but no access key
- **THEN** ccl reports that the provider has no quota interface, names the missing half of the pair, and makes no request to the quota interface

#### Scenario: a temporary access key carries its session token
- **WHEN** the access key comes with a session token
- **THEN** ccl sends the session token with the request and includes it among the signed headers

#### Scenario: a rejected signature is reported as such
- **WHEN** the quota interface rejects the signature of the request
- **THEN** ccl reports the failure with the interface's own reason, and reports no used percentage for the provider in that cycle

### Requirement: ccl stores the quota in a local data file

ccl MUST store the quota of every provider in a single local data file, and MUST record for each provider the time at which its quota was fetched.

The data file MUST be written atomically, so that a concurrent reader never observes a partially written file, and MUST be readable only by the user.

The data file MUST NOT contain the API key in plain text. When it identifies which quota pool a provider's quota belongs to, it MUST use a hash of that pool's endpoint and API key.

The data file MUST NOT keep an entry for a provider that no longer exists, and MUST keep the entry of a provider whose latest refresh failed.

The data file MUST record the reason of the most recent failed refresh of a provider, so that a consumer that reads the file can tell why the quota of that provider was not updated. That reason MUST NOT carry the provider's access key or secret key, and MUST be truncated to a bounded length so that a verbose response body cannot grow the file without bound.

#### Scenario: the data file records when the quota was fetched
- **WHEN** ccl records the quota of a provider
- **THEN** the recorded entry carries the time at which that quota was fetched

#### Scenario: the data file holds no plaintext key
- **WHEN** ccl writes the data file
- **THEN** the data file contains no plaintext API key

#### Scenario: the data file is written atomically
- **WHEN** ccl writes the data file
- **THEN** a reader either sees the previous content or the new content, never a partially written file

#### Scenario: an entry of a removed provider is dropped
- **WHEN** a provider that was recorded in the data file no longer exists
- **THEN** ccl stops recording an entry for it

#### Scenario: the data file records why a refresh failed
- **WHEN** the refresh of a provider fails and ccl keeps that provider's entry
- **THEN** the recorded entry carries the reason of that failure and the time at which it happened

#### Scenario: a provider that never succeeded still records the reason
- **WHEN** the refresh of a provider fails and that provider has no recorded quota yet
- **THEN** the recorded entry of that provider carries the reason of the failure and carries no quota data

#### Scenario: a successful refresh clears the recorded reason
- **WHEN** the refresh of a provider succeeds after an earlier failure
- **THEN** the recorded entry of that provider carries no failure reason

### Requirement: ccl reports the quota through a command that reads the local data file

ccl MUST provide a command that reports the quota of a provider. The command MUST read the recorded quota from the local data file — either by reading that file itself, or by asking the daemon, which reads that same file — and MUST NOT make a request to the quota interface itself.

When the daemon is reachable, the command MUST obtain the quota through the daemon and MUST report the document the daemon serves, so that the command and a consumer that reads the quota over the daemon's endpoint report the same document for the same provider. When the daemon cannot be reached, the command MUST read the local data file itself and MUST report the same document it would have reported through the daemon.

Its JSON output MUST carry the dimensions of the quota as a list, each with a kind, a duration where one is known, a used percentage where one can be derived, and a reset time where one is known. A dimension that could not be determined MUST be absent from the list rather than reported as an empty value.

The command MUST accept the provider to report on as an explicit option. When no option is given, it MUST fall back to the provider named by the `CCL_PROVIDER` environment variable, and then to the provider recorded as active. This lets a consumer that runs inside a session started by ccl name the provider without knowing ccl's own state.

The command MUST report whether the quota it returns is stale, by comparing the time at which the quota was fetched against the refresh interval of that provider. When the refresh interval of that provider cannot be read, the command MUST use 60 seconds for that comparison. The comparison MUST allow for the fact that the time of the fetch is recorded with a resolution of one second, so that a quota that is refreshed on schedule is not reported as stale between two refreshes.

The command MUST report the time at which the quota it returns was fetched, so that a consumer can tell how old the data is without consulting the data file.

The command MUST report the reason of the most recent failed refresh of that provider when one is recorded, so that the reason is visible to a consumer without consulting the data file.

When the provider has no quota interface, the command MUST exit with status 2 and MUST NOT print a quota document. When the provider has no quota interface because a required credential could not be obtained, the command MUST name that credential in the message it prints. When no quota has been recorded for the provider, the command MUST exit with status 1 and MUST NOT print a quota document, and the message it prints MUST carry the reason of the most recent failed refresh when one is recorded. Only a successful report MUST exit with status 0.

A missing quota MUST NOT prevent the launch of Claude Code, and MUST NOT affect the provider's own configuration.

#### Scenario: the JSON output carries a list of dimensions
- **WHEN** the command runs for a provider with a recorded quota
- **THEN** its JSON output carries a `dimensions` list whose entries carry a `kind` and, where derivable, a `used_percentage`

#### Scenario: the command makes no request to a quota interface
- **WHEN** the command runs
- **THEN** it makes no request to any quota interface

#### Scenario: the provider comes from the environment
- **WHEN** the command runs with the environment variable `CCL_PROVIDER` set to `minimax-m3` and no explicit option
- **THEN** it reports the quota of `minimax-m3`

#### Scenario: an explicit provider wins over the environment
- **WHEN** the command runs with the environment variable `CCL_PROVIDER` set to `minimax-m3` and the option naming `minimax-m3-stliu14`
- **THEN** it reports the quota of `minimax-m3-stliu14`

#### Scenario: a provider without a quota interface exits with status 2
- **WHEN** the command runs for a provider that has no quota interface
- **THEN** it exits with status 2 and prints no quota document

#### Scenario: a provider whose credential is missing is named
- **WHEN** the command runs for a provider that has no quota interface because its access key could not be obtained
- **THEN** it exits with status 2 and its message names the access key that is missing

#### Scenario: a provider without a recorded quota exits with status 1
- **WHEN** the command runs for a provider that has no recorded quota
- **THEN** it exits with status 1 and prints no quota document

#### Scenario: an old quota is reported as stale
- **WHEN** the recorded quota of a provider was fetched longer ago than that provider's refresh interval
- **THEN** the command reports the quota and marks it stale

#### Scenario: a quota refreshed on schedule is not reported as stale
- **WHEN** the quota of a provider was refreshed on schedule and the recorded fetch time is up to one second older than the refresh interval because of its resolution
- **THEN** the command reports the quota without marking it stale

#### Scenario: a missing quota does not block the launch
- **WHEN** no quota has been recorded for the selected provider
- **THEN** ccl reports the failure and the launch of Claude Code proceeds unaffected

#### Scenario: the command reads the quota through the daemon when the daemon is reachable
- **WHEN** the command runs for a provider with a recorded quota while the daemon is running
- **THEN** the command obtains the quota from the daemon and reports the document the daemon serves

#### Scenario: the command reads the quota itself when the daemon cannot be reached
- **WHEN** the command runs for a provider with a recorded quota while the daemon is not running, or the daemon cannot be reached
- **THEN** the command reads the local data file itself and reports the same document it would have reported through the daemon

#### Scenario: the command does not report an absent quota because the daemon is down
- **WHEN** the command runs for a provider with a recorded quota while the daemon cannot be reached
- **THEN** the command exits with status 0 and prints the quota document

#### Scenario: both paths agree on the document
- **WHEN** the daemon serves a provider's quota and the quota command runs for that same provider
- **THEN** the document the command prints carries the same fields and the same stale verdict as the document the daemon serves

#### Scenario: the failure reason is reported
- **WHEN** the recorded quota of a provider carries the reason of its most recent failed refresh
- **THEN** the command's output carries that reason
