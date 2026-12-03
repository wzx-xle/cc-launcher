# provider-quota Specification

## Purpose
TBD - created by archiving change provider-quota. Update Purpose after archive.
## Requirements
### Requirement: ccl resolves the quota adapter and endpoint of a provider

ccl MUST determine which quota adapter serves the selected provider, and which quota endpoint it queries, before querying any quota.

When the provider configuration declares a top-level `quota` object, ccl MUST take the adapter from its `source` field and MUST NOT apply host-based adapter detection. When the `quota` object declares an `endpoint`, ccl MUST use that URL as the quota endpoint and MUST NOT derive one.

Otherwise ccl MUST detect the adapter from the host of the provider's `ANTHROPIC_BASE_URL`: after removing a leading `api.` or `www.`, the host MUST equal `minimax.cn` or `minimax.io` for the MiniMax adapter to be selected. A host that merely contains the substring `minimax` MUST NOT be recognized, because a self-hosted relay under such a name would be given a derived endpoint that does not exist.

ccl MUST detect the Volcengine Ark adapter from a base URL whose host has the shape `ark.<region>.volces.com` and whose path contains `/api/plan`. The path MUST be part of the detection, because the pay-as-you-go deployment of the same host serves the path `/api/v3` and carries no Agent Plan, so that a host-only rule would select a plan interface for a deployment that has no plan.

Endpoint derivation MUST be performed by the selected adapter, not by a single global rule: the MiniMax adapter derives `https://www.<host>/v1/token_plan/remains`, while the DeepSeek adapter derives `https://<host>/user/balance` and the New API adapter derives `<base url>/api/usage/token/`. ccl MUST NOT hardcode a single host for any adapter: the Chinese and the international MiniMax deployments use different API keys, so the endpoint MUST follow the provider's own base URL. The Volcengine Ark adapter derives its endpoint from the region in the base URL's host, because the interface of that vendor is served from a different host than the deployment itself.

ccl MUST follow HTTP redirects when it queries a quota endpoint, and MUST keep sending the provider's API key on a redirect that stays within the same host. ccl MUST NOT rewrite the scheme of a configured or derived quota endpoint: an endpoint that serves plain HTTP only would stop working if it were upgraded to HTTPS.

When ccl derives an endpoint from the provider's base URL, it MUST remove the base URL's trailing slashes before appending the path, so that a base URL written with a trailing slash does not produce an endpoint with a doubled slash.

The New API endpoint MUST end with a slash. The interface's own route carries it — a request without it is answered with a redirect — and a gateway that mounts the New API under a path prefix forwards that redirect with the prefix stripped, so that following it reaches the gateway's root instead of the interface. Requesting the endpoint with the slash in the first place reaches the interface directly.

A provider that has neither a configured `quota` object nor a recognized base URL MUST be reported as having no quota interface, and ccl MUST NOT attempt a request against a derived endpoint.

#### Scenario: the configured source selects the adapter
- **WHEN** the selected provider's configuration contains `"quota": {"source": "newapi"}`
- **THEN** ccl queries the quota with the New API adapter and applies no host-based adapter detection

#### Scenario: the MiniMax endpoint is derived from the base URL
- **WHEN** the selected provider's `ANTHROPIC_BASE_URL` is `https://api.minimax.cn/anthropic`
- **THEN** the quota endpoint is `https://www.minimax.cn/v1/token_plan/remains`

#### Scenario: the international endpoint follows the base URL
- **WHEN** the selected provider's `ANTHROPIC_BASE_URL` is `https://api.minimax.io/anthropic`
- **THEN** the quota endpoint is `https://www.minimax.io/v1/token_plan/remains`

#### Scenario: the DeepSeek endpoint keeps the host of the base URL
- **WHEN** the selected provider's `ANTHROPIC_BASE_URL` is `https://api.deepseek.com/anthropic`
- **THEN** the quota endpoint is `https://api.deepseek.com/user/balance`

#### Scenario: the New API endpoint follows the base URL prefix
- **WHEN** the selected provider's `ANTHROPIC_BASE_URL` is `https://one.example.com/api/llm/console/chat`
- **THEN** the quota endpoint is `https://one.example.com/api/llm/console/chat/api/usage/token/`

#### Scenario: the Volcengine Ark endpoint follows the region of the base URL
- **WHEN** the selected provider's `ANTHROPIC_BASE_URL` is `https://ark.cn-beijing.volces.com/api/plan`
- **THEN** the quota endpoint is `https://ark.cn-beijing.volcengineapi.com/?Action=GetAFPUsage&Version=2024-01-01`

#### Scenario: the pay-as-you-go deployment of the same host is not recognized
- **WHEN** the selected provider's `ANTHROPIC_BASE_URL` is `https://ark.cn-beijing.volces.com/api/v3` and the configuration declares no `quota` object
- **THEN** ccl reports that the provider has no quota interface and makes no request

#### Scenario: a declared endpoint overrides the derivation
- **WHEN** the selected provider's configuration contains `"quota": {"source": "newapi", "endpoint": "https://quota.example.com/api/usage/token"}`
- **THEN** ccl queries `https://quota.example.com/api/usage/token` and applies no derivation

#### Scenario: a lookalike host is not recognized
- **WHEN** the selected provider's `ANTHROPIC_BASE_URL` is `https://minimax-proxy.corp.example/anthropic` and the configuration declares no `quota` object
- **THEN** ccl reports that the provider has no quota interface and makes no request

#### Scenario: a redirect is followed
- **WHEN** the quota endpoint answers with a redirect to another address on the same host
- **THEN** ccl follows the redirect and keeps sending the provider's API key

#### Scenario: a plain HTTP endpoint is not rewritten
- **WHEN** the quota endpoint is `http://quota.internal.example/usage`
- **THEN** ccl queries it over plain HTTP rather than upgrading it to HTTPS

#### Scenario: a base URL with a trailing slash yields a single slash
- **WHEN** the selected provider's `ANTHROPIC_BASE_URL` is `https://one.example.com/api/llm/console/chat/`
- **THEN** the quota endpoint is `https://one.example.com/api/llm/console/chat/api/usage/token/`

### Requirement: ccl models the quota as a list of dimensions

ccl MUST report the quota of a provider as a list of dimensions rather than as a fixed set of named windows, because providers differ in which windows they have.

Each dimension MUST carry an identifier, a label, a kind, the duration of its window, the amount used, the total amount, the amount remaining, a unit, a reset time and an expiry time. A value that the interface did not report MUST be absent rather than reported as zero.

The kind MUST distinguish a dimension that has both a period and a total (`window`), a dimension that has a total but no period (`quota`), and a dimension that has no total (`balance`).

The used percentage MUST be derived by ccl rather than taken from the interface: it MUST be the used amount divided by the total amount, as a percentage, and it MUST be absent when the total amount is unknown, when the total is zero, or when the dimension is unlimited.

The used amount and the remaining amount MUST be reported as separate values. They MUST NOT be merged into a single amount, because the used amount and the remaining amount have opposite meanings.

The label and the unit of a dimension MUST consist only of ASCII characters, because a consumer renders them into a terminal line and a missing glyph would make them unreadable. The label of a dimension that has a window MUST be derived from the dimension's duration rather than taken from the interface. The label of a dimension without a window MUST be the dimension's unit. ccl MUST NOT take a label from a raw string reported by the interface.

#### Scenario: a window label comes from the duration
- **WHEN** a dimension has a duration of 18000 seconds
- **THEN** its label is `5h`

#### Scenario: a balance label comes from the unit
- **WHEN** a dimension has no window and its unit is `CNY`
- **THEN** its label is `CNY`

#### Scenario: labels carry no non-ASCII characters
- **WHEN** ccl reports the quota of any supported provider
- **THEN** every reported label and unit consists only of ASCII characters

#### Scenario: a window dimension carries its duration and reset time
- **WHEN** the interface reports a window that lasts 18000 seconds and resets at a known time
- **THEN** the dimension's kind is `window`, its duration is 18000 seconds and it carries that reset time

#### Scenario: a total without a period is a quota dimension
- **WHEN** the interface reports a granted total of 200000000 and a used amount of 2576 and no period
- **THEN** the dimension's kind is `quota` and its duration is absent

#### Scenario: a remaining amount without a total is a balance dimension
- **WHEN** the interface reports a remaining amount of 110 and no total
- **THEN** the dimension's kind is `balance` and the used percentage is absent

#### Scenario: the used percentage is derived
- **WHEN** a dimension reports a used amount of 2576 and a total of 200000000
- **THEN** the reported used percentage is 0.001288

#### Scenario: a missing total leaves the percentage absent
- **WHEN** a dimension reports a used amount but no total
- **THEN** the reported used percentage is absent rather than zero

#### Scenario: used and remaining stay separate
- **WHEN** a dimension reports a used amount of 2576 and a remaining amount of 199997424
- **THEN** the dimension carries the used amount and the remaining amount as distinct values

### Requirement: ccl reads a MiniMax quota interface

ccl MUST send the provider's API key as a bearer token to the MiniMax quota endpoint.

ccl MUST determine the outcome from the response body's `base_resp.status_code`, not from the HTTP status code: the quota interface answers with HTTP 200 even when the request failed, and reports the failure in `base_resp.status_code` and `base_resp.status_msg`. A response whose `base_resp.status_code` is not `0` MUST be treated as a failure.

ccl MUST read the remaining percentage of the five-hour window from the entry whose `model_name` is `general`, falling back to the first entry when no such entry exists. The remaining percentage of the weekly window MUST be read from the same entry. An empty `model_remains` array MUST leave the corresponding dimension absent rather than reported as zero.

ccl MUST convert the remaining percentage into a used percentage by subtracting it from 100, so that the value means the same thing as the used percentage reported for every other provider. ccl MUST clamp the result to the range 0 to 100.

ccl MUST derive the duration of each window from the interval the interface reports for it, and MUST NOT assume that the first window lasts five hours or that the second lasts seven days. ccl MUST derive the reset time of a window from the milliseconds remaining until that window resets, added to the current time, and MUST report it as a Unix timestamp in seconds.

ccl MUST NOT interpret the interface's interval status fields, whose values are not documented; it MUST carry their raw values in the dimension's raw data instead.

#### Scenario: the quota is read from the response
- **WHEN** the quota endpoint returns `current_interval_remaining_percent: 41` and `current_weekly_remaining_percent: 70`
- **THEN** the reported five-hour used percentage is 59 and the reported weekly used percentage is 30

#### Scenario: an error body with HTTP 200 is a failure
- **WHEN** the quota endpoint answers HTTP 200 with `base_resp.status_code: 1004`
- **THEN** ccl reports the failure with the message from `base_resp.status_msg`

#### Scenario: the reset time comes from the remaining milliseconds
- **WHEN** the quota endpoint returns `remains_time: 3600000` and `weekly_remains_time: 86400000`
- **THEN** the reported five-hour reset time is about one hour ahead and the weekly reset time about one day ahead

#### Scenario: the window duration comes from the reported interval
- **WHEN** the quota endpoint returns `start_time` and `end_time` that are 18000000 milliseconds apart
- **THEN** the reported duration of that window is 18000 seconds

#### Scenario: a general entry is preferred
- **WHEN** the quota endpoint returns a `model_remains` array whose first entry has `model_name: "other"` and whose second entry has `model_name: "general"`
- **THEN** ccl reads the percentages from the `general` entry

#### Scenario: an empty array leaves the dimension absent
- **WHEN** the quota endpoint returns `model_remains: []`
- **THEN** the reported quota carries no dimension for that window

### Requirement: ccl reads a DeepSeek quota interface

ccl MUST send the provider's API key as a bearer token to the DeepSeek quota endpoint.

ccl MUST determine the outcome from the HTTP status code, because the balance interface reports authentication failures with HTTP 401. ccl MUST tolerate a failure body that is not JSON, because the interface answers with a plain-text message when the request carries no authorization header at all.

ccl MUST read the remaining amount from the `balance_infos` entry and MUST report its currency as the dimension's unit. The amounts are reported as strings and MUST be converted to numbers.

ccl MUST report the balance as a dimension without a total, because the interface reports only the remaining amount and no granted total, so that no used percentage is derived from it.

ccl MUST report the interface's availability flag as a remaining amount of zero when it reports the account as unavailable.

#### Scenario: the balance is read from the response
- **WHEN** the balance endpoint returns `balance_infos` with `currency: "CNY"` and `total_balance: "110.00"`
- **THEN** ccl reports a dimension whose remaining amount is 110 and whose unit is `CNY`

#### Scenario: a plain-text failure is understood
- **WHEN** the balance endpoint answers HTTP 401 with a body that is not JSON
- **THEN** ccl reports the failure and does not treat the body as a quota

#### Scenario: an unavailable account reads as no balance
- **WHEN** the balance endpoint returns `is_available: false`
- **THEN** ccl reports a dimension whose remaining amount is zero

### Requirement: ccl reads a New API quota interface

ccl MUST send the provider's API key as a bearer token to the New API quota endpoint.

ccl MUST determine the outcome from the response body's `code` field, which is `true` on success, and MUST treat any other value as a failure. ccl MUST tolerate a failure body that carries an `error` object instead, because a rejected key is answered with HTTP 401 before the interface itself answers.

ccl MUST read the granted total, the used amount and the remaining amount from the response's `data` object, and MUST report the used amount as the dimension's used amount and the granted total as its total, so that a used percentage is derived.

ccl MUST report the granted total as the total rather than as the remaining amount, because the granted total is the ceiling the token was created with and the remaining amount is what is left of it.

ccl MUST convert the amounts into the unit named by the configuration, dividing them by the configured `quotaPerUnit` when one is configured, and MUST otherwise assume the default of 500000. ccl MUST report a dimension as unlimited when the interface reports `unlimited_quota` as true, in which case no used percentage MUST be derived.

ccl MUST report the expiry time when the interface reports one that is not zero.

#### Scenario: the granted total becomes the total of the dimension
- **WHEN** the quota endpoint returns `total_granted: 200000000`, `total_used: 2576` and `total_available: 199997424`
- **THEN** ccl reports a dimension whose total is 200000000, whose used amount is 2576 and whose remaining amount is 199997424

#### Scenario: the amounts are converted into the configured unit
- **WHEN** the quota endpoint returns `total_granted: 200000000` and the configuration declares `quotaPerUnit: 500000` and `displayUnit: "USD"`
- **THEN** ccl reports the dimension in the unit `USD` with a total of 400 and a used amount of 0.005152

#### Scenario: an error code is a failure
- **WHEN** the quota endpoint answers with `code: false` and a message
- **THEN** ccl reports the failure with that message

#### Scenario: a rejected key is understood
- **WHEN** the quota endpoint answers HTTP 401 with an `error` object
- **THEN** ccl reports the failure and does not treat the body as a quota

#### Scenario: an unlimited token has no percentage
- **WHEN** the quota endpoint returns `unlimited_quota: true`
- **THEN** ccl reports the dimension as unlimited and derives no used percentage

#### Scenario: a zero expiry means no expiry
- **WHEN** the quota endpoint returns `expires_at: 0`
- **THEN** the reported dimension carries no expiry time

### Requirement: ccl queries the quota over the provider's own network path

When ccl queries a quota interface, it MUST reach it over the network path that the provider itself uses. It MUST take the proxy settings from that provider's `env` block — `HTTP_PROXY`, `HTTPS_PROXY` and `NO_PROXY` — and MUST NOT use the proxy settings of the daemon's own environment.

ccl MUST NOT send the quota request through a proxy when the quota endpoint's host is excluded by the provider's `NO_PROXY` list, and MUST honor both the upper-case and the lower-case spelling of that list. A host excluded by `NO_PROXY` MUST be matched by suffix, so that a list entry of `.example.com` excludes `api.example.com`.

The reason for this requirement is that a provider's `env` block is delivered to Claude Code through the `--settings` parameter rather than through the environment of the daemon: a provider reachable only through a proxy would work for Claude Code while a quota query issued without that proxy would fail.

#### Scenario: a proxied provider is queried through its proxy
- **WHEN** the selected provider's `env` block contains `HTTP_PROXY` and no `NO_PROXY`
- **THEN** ccl sends the quota request through that proxy

#### Scenario: an excluded host is queried directly
- **WHEN** the selected provider's `env` block contains `NO_PROXY` with the entry `.example.com` and the quota endpoint's host is `api.example.com`
- **THEN** ccl sends the quota request directly, without a proxy

#### Scenario: the lower-case no-proxy list is honored
- **WHEN** the selected provider's `env` block contains `no_proxy` with the entry `.example.com` and the quota endpoint's host is `api.example.com`
- **THEN** ccl sends the quota request directly, without a proxy

### Requirement: ccl refreshes the quota periodically in the daemon

ccl MUST refresh the quota of the providers that declare a quota interface, on a periodic schedule, and MUST do that work in the daemon rather than in the process that reports the quota.

The refresh interval MUST default to 60 seconds, and a provider MUST be able to override it through its `quota` configuration.

The daemon MUST refresh every quota pool that has a provider which declares a quota interface **and that has reported activity recently**, and MUST NOT refresh a quota pool that has none. A provider counts as recently active when it has reported activity within the recent window. When any provider of a quota pool is recently active, the daemon MUST refresh that pool and MUST record the result for every provider of that pool, because the quota of a pool is a single fact and MUST NOT be recorded with different values for different providers. The daemon MUST NOT query a pool whose providers are all outside that window, because the quota of a provider that nobody is using is not worth the request. Two providers that resolve to the same quota endpoint and the same pool key MUST be queried once for that cycle, and the result MUST be recorded for both.

The pool key MUST default to the provider's API key, and an adapter MAY declare a different pool key for its provider, because the quota of some vendors is counted per account rather than per API key. A pool key that names an access key MUST NOT be recorded in clear text in the local data file.

A quota pool that has no recently active provider MUST still be refreshed when its recorded quota is older than a freshness threshold of 10 minutes, so that a user who switches to such a provider does not see a quota that is far out of date. The freshness threshold MUST bound how often such a pool is queried, so that a pool without active providers is not queried on every refresh cycle.

The daemon MUST NOT query a provider whose recorded quota is younger than that provider's refresh interval. The age of a recorded quota MUST be derived from the time recorded in the local data file rather than from a time kept only in the daemon's memory, so that a quota recorded by an on-demand refresh counts as a recent refresh.

The daemon MUST refresh a provider immediately when it starts, rather than waiting for the first interval to elapse, so that a quota is available as soon as the daemon is up. Starting the daemon MUST NOT leave that first refresh with no provider to query, and the daemon MUST fall back to the recorded active provider when it has no activity of its own yet.

A refresh that fails MUST NOT discard the previously recorded quota of that provider.

Providers that share a refresh interval MUST NOT be queried at the same moment, because an interface that serves several providers at once can reject the burst. Each quota pool MUST occupy a fixed position within its refresh interval, and that position MUST be kept across refreshes so that the interval of a pool stays exactly as long as the provider configured. The position MUST be derived from the quota pools that share the interval, so that their requests are spread over the interval instead of issued together.

Within a single refresh cycle, the daemon MUST leave a minimum gap between two consecutive requests, and the gap MUST be configurable per provider.

The daemon MUST also leave a minimum gap between two requests to the same quota interface, even when the two requests belong to different quota pools and fall in different refresh cycles. That gap MUST default to 10 seconds and MUST be configurable per provider. The daemon MUST remember, across refresh cycles, when it last queried each interface, so that the gap also applies to requests separated by a cycle boundary.

When an interface reports that it is rate limiting the caller, ccl MUST stop querying that provider for a while instead of retrying on every cycle. The wait MUST grow with each consecutive rejection and MUST be capped, and it MUST be recorded in the local data file so that it also applies to an on-demand refresh and survives a restart of the daemon. A provider that is not being queried MUST keep its previously recorded quota.

The wait MUST be recorded against the quota interface rather than against a single provider, because an interface may limit the whole account or the caller's address rather than the API key alone. The quota pools that resolve to the same interface MUST therefore be held back together: when one of them is recorded as waiting, the others of that interface are not queried either.

A quota pool whose API key has been replaced MUST still be held back by the wait recorded for its interface, because the interface may be limiting the account rather than the key.

A wait MUST NOT be discarded entirely because a single refresh of that interface succeeded. A successful refresh MUST reduce the recorded wait by one step instead, so that a wait which grew under repeated rejections is not reset by one lucky success.

#### Scenario: the quota is refreshed on the default interval
- **WHEN** a provider declares a quota interface and no refresh interval
- **THEN** ccl refreshes its quota every 60 seconds

#### Scenario: the refresh interval can be overridden
- **WHEN** a provider's quota configuration declares a refresh interval of 300 seconds
- **THEN** ccl refreshes its quota every 300 seconds

#### Scenario: providers sharing a key are queried once
- **WHEN** two providers resolve to the same quota endpoint and the same API key
- **THEN** ccl queries the quota interface once for that cycle and records the result for both providers

#### Scenario: providers sharing an account are queried once
- **WHEN** two providers resolve to the same quota endpoint and the same access key, but carry different API keys
- **THEN** ccl queries the quota interface once for that cycle and records the result for both providers

#### Scenario: a provider that was not active recently is not queried
- **WHEN** every provider of a quota pool declares a quota interface but none of them has reported activity within the recent window, and the pool's recorded quota is younger than the freshness threshold
- **THEN** ccl does not query the quota interface for that pool

#### Scenario: a provider that is active is queried
- **WHEN** a provider has reported activity within the recent window
- **THEN** ccl queries the quota interface for that provider

#### Scenario: an active provider refreshes the whole pool
- **WHEN** one provider of a quota pool has reported activity within the recent window and another provider of the same pool has not
- **THEN** ccl queries that pool once and records the result for both providers, so that both report the same quota

#### Scenario: a pool without active providers is refreshed once it goes out of date
- **WHEN** no provider of a quota pool has reported activity within the recent window and the pool's recorded quota is older than the freshness threshold
- **THEN** ccl queries that pool and records the result for every provider of that pool

#### Scenario: a pool without active providers is not queried on every cycle
- **WHEN** no provider of a quota pool has reported activity within the recent window and the pool's recorded quota is younger than the freshness threshold
- **THEN** ccl does not query that pool again in that cycle, so that it is not queried more often than the freshness threshold allows

#### Scenario: a recently recorded quota is not queried again
- **WHEN** the recorded quota of a provider was fetched less than that provider's refresh interval ago
- **THEN** ccl does not query the quota interface for that provider in that cycle

#### Scenario: an on-demand refresh counts as a recent refresh
- **WHEN** the quota of a provider was recorded by an on-demand refresh and the daemon refreshes afterwards
- **THEN** ccl does not query the quota interface for that provider until its refresh interval has elapsed

#### Scenario: the daemon refreshes without waiting
- **WHEN** the daemon starts
- **THEN** ccl refreshes the quotas immediately instead of waiting for the first interval to elapse

#### Scenario: the first refresh after starting queries the recorded active provider
- **WHEN** the daemon starts and has not seen any activity of its own yet
- **THEN** ccl queries the quota pool of the recorded active provider in that first refresh

#### Scenario: a failed refresh keeps the previous quota
- **WHEN** a refresh of a provider fails
- **THEN** ccl keeps the previously recorded quota of that provider

#### Scenario: providers of the same interval are not queried together
- **WHEN** eight providers share a refresh interval of 60 seconds
- **THEN** ccl does not issue their eight requests at the same moment but spreads them over the interval

#### Scenario: the position within the interval is kept
- **WHEN** a provider's quota pool has been assigned a position within its refresh interval
- **THEN** ccl refreshes that provider at that position again in every following interval, so that the interval stays exactly as long as the provider configured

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

### Requirement: ccl can refresh a provider's quota on demand

ccl MUST provide an option that makes the quota command query the quota interface of the selected provider, record the result in the local data file, and report it. When that option is given, the command MUST make a request to the quota interface; without it, the command MUST make none. Providers that share the quota pool MUST receive the same recorded result, because the quota of a pool is a single fact and MUST NOT be recorded with different values for different providers.

The on-demand refresh MUST NOT require the daemon to be running.

When the on-demand refresh fails, the command MUST exit with status 1 and MUST leave the previously recorded quota of that provider untouched.

A provider that has no quota interface MUST be reported with status 2 without any request being made, whether the on-demand refresh was asked for or not.

#### Scenario: the on-demand refresh records the quota
- **WHEN** the command runs with the on-demand refresh option for a provider with a quota interface
- **THEN** it queries the quota interface, records the result in the local data file, and reports it

#### Scenario: providers of the same pool record the same result
- **WHEN** the command runs with the on-demand refresh option for a provider whose quota pool is also referenced by another provider
- **THEN** it records the result for the other provider as well, so that both report the same quota

#### Scenario: the on-demand refresh needs no daemon
- **WHEN** the command runs with the on-demand refresh option while the daemon is not running
- **THEN** it still queries the quota interface and records the result

#### Scenario: a failed on-demand refresh keeps the recorded quota
- **WHEN** the on-demand refresh fails
- **THEN** the command exits with status 1 and the previously recorded quota of that provider is left untouched

#### Scenario: a provider without a quota interface is not queried
- **WHEN** the command runs with the on-demand refresh option for a provider that has no quota interface
- **THEN** it exits with status 2 and makes no request

### Requirement: ccl warns about a provider whose base URL is not encrypted

ccl MUST warn when the selected provider's `ANTHROPIC_BASE_URL` uses the `http` scheme, because the provider's API key would then travel over the network unencrypted on the first request. ccl MUST NOT rewrite the provider's base URL on the user's behalf.

The warning MUST NOT prevent the launch.

#### Scenario: a plaintext base URL is reported
- **WHEN** the selected provider's `ANTHROPIC_BASE_URL` starts with `http://`
- **THEN** ccl reports a warning naming the provider and the plain-text base URL, and the launch proceeds

### Requirement: ccl declares the provider it selected to the daemon

When ccl starts Claude Code with a selected provider, it MUST tell the daemon which provider that session uses, so that the quota of that provider is refreshed right away instead of waiting for the session to report activity.

The declaration MUST NOT delay the launch of Claude Code, and a daemon that cannot be reached MUST NOT stop the launch.

The daemon MUST accept the declaration only when it arrives over a loopback connection, and MUST refuse a declaration that arrives from a source address that is not a loopback address. The decision MUST be based on the address of the peer the daemon actually accepted the connection from, and MUST NOT be based on any header the request carries, because the daemon serves the endpoint directly and has no trusted forwarding chain.

The daemon MUST treat a declared provider as recently active, and MUST refresh the quota pool of that provider in that cycle. A provider that becomes active this way MUST be queried without waiting for its refresh interval to elapse, when its recorded quota is older than that interval.

The daemon MUST accept a provider name only when it names a provider that is configured, and MUST reject a name that names no configured provider.

#### Scenario: the selected provider is declared to the daemon
- **WHEN** ccl starts Claude Code with a selected provider
- **THEN** ccl tells the daemon which provider that session uses

#### Scenario: the declaration does not delay the launch
- **WHEN** the daemon cannot be reached while ccl declares the selected provider
- **THEN** ccl starts Claude Code unaffected

#### Scenario: the declared provider is refreshed in that cycle
- **WHEN** the daemon receives a declaration for a provider whose recorded quota is older than its refresh interval
- **THEN** the daemon queries that provider's quota pool in that cycle

#### Scenario: an unknown provider name is rejected
- **WHEN** the daemon receives a declaration for a name that matches no configured provider
- **THEN** the daemon rejects it and queries no quota interface

#### Scenario: a declaration from outside the loopback is refused
- **WHEN** the daemon receives a declaration from a source address that is not a loopback address
- **THEN** the daemon refuses the declaration and queries no quota interface

#### Scenario: ccl's own declaration is still accepted
- **WHEN** ccl declares the selected provider to the daemon it started on the same machine
- **THEN** the daemon accepts the declaration and treats that provider as recently active

#### Scenario: a forwarded address does not grant access
- **WHEN** the daemon receives a declaration over a loopback connection but the request carries a header naming a non-loopback address as its origin
- **THEN** the daemon accepts the declaration, because the header does not decide the answer

### Requirement: ccl reads a codex2api quota interface

ccl MUST send the provider's API key as a bearer token to the codex2api quota endpoint.

ccl MUST derive the endpoint from the provider's base URL by appending the path `/api/key-usage/summary` to the base URL with its trailing slashes removed, so that a deployment served under a path prefix keeps that prefix. ccl MUST report a failure when the base URL is empty.

ccl MUST NOT identify a codex2api deployment from its host. A codex2api deployment can be served from any host, and a wrong identification would send the user's API key to an address that is not a codex2api deployment. The adapter MUST therefore only be used when the provider's quota configuration names it explicitly.

ccl MUST read the used amount from the response's `key.quota_used` and the ceiling from the response's `key.quota_limit`, and MUST report the ceiling as the dimension's total so that a used percentage is derived.

ccl MUST report the dimension as unlimited when the interface reports `quota_limit` as zero, in which case no used percentage is derived and no total is reported. A zero ceiling means the key has no amount limit, so there is no denominator to derive a percentage from.

ccl MUST NOT report the lifetime total from the response's `key.total_used` as the used amount of the dimension, because the lifetime total and the used amount are counted over different periods and the ratio between them and the ceiling would be wrong. The lifetime total MUST be preserved in the dimension's raw fields instead.

ccl MUST NOT report a reset time for the dimension, because the period of the used amount ends when an administrator resets the key's quota, and that moment cannot be known in advance.

ccl MUST treat an HTTP 404 from the endpoint as a failure, because the interface answers that way when the deployment has the public usage page turned off.

ccl MUST treat a response whose body cannot be parsed as a failure.

A failure MUST leave the previously recorded quota of that provider in place, so that a disabled usage page or a changed response shape does not discard the quota that was already known.

#### Scenario: the used amount and the ceiling become the dimension
- **WHEN** the quota endpoint returns `quota_used: 0.8024772` and `quota_limit: 100`
- **THEN** ccl reports a dimension whose used amount is 0.8024772 and whose total is 100

#### Scenario: a zero ceiling means the key has no limit
- **WHEN** the quota endpoint returns `quota_used: 0.8024772` and `quota_limit: 0`
- **THEN** ccl reports the dimension as unlimited and derives no used percentage

#### Scenario: the lifetime total is not the used amount
- **WHEN** the quota endpoint returns `quota_used: 0.8`, `total_used: 12.5` and `quota_limit: 100`
- **THEN** ccl reports the used amount as 0.8 and keeps 12.5 in the dimension's raw fields

#### Scenario: the endpoint is derived from the base URL
- **WHEN** a provider's base URL is `http://codex2api.internal:8317/`
- **THEN** ccl queries `http://codex2api.internal:8317/api/key-usage/summary`

#### Scenario: a path prefix of the base URL is kept
- **WHEN** a provider's base URL is `https://gw.example.com/codex2api`
- **THEN** ccl queries `https://gw.example.com/codex2api/api/key-usage/summary`

#### Scenario: the deployment is not recognized from its host
- **WHEN** a provider's base URL is `http://codex2api.internal:8317` and its quota configuration does not name the adapter
- **THEN** ccl reports that the provider has no quota interface

#### Scenario: the usage page is turned off
- **WHEN** the quota endpoint answers HTTP 404
- **THEN** ccl reports the failure and keeps the previously recorded quota

#### Scenario: the response shape changed
- **WHEN** the quota endpoint answers with a body that cannot be parsed into the expected fields
- **THEN** ccl reports the failure and keeps the previously recorded quota

### Requirement: ccl reads a Volcengine Ark Agent Plan quota interface

ccl MUST query the quota interface of a Volcengine Ark Agent Plan deployment at `https://ark.<region>.volcengineapi.com/?Action=GetAFPUsage&Version=2024-01-01`, and MUST derive `<region>` from the region in the provider's base URL host.

ccl MUST report one dimension per window that constrains text model inference: a five hour window, a weekly window and a monthly window. Each dimension MUST carry the window's duration, so that the five hour window carries a duration of 5 hours, the weekly window 7 days and the monthly window 30 days. ccl MUST report these dimensions as windows that reset.

ccl MUST report the quota as the quota of the account that owns the access key, and MUST NOT present it as the quota of a single API key. The interface of that vendor takes no API key as an input, so the quota it reports belongs to the account and is shared by every key and every tool that spends from the same subscription. ccl MUST NOT derive a per-key quota from a usage report instead, because such a report carries no ceiling and therefore yields no percentage.

ccl MUST NOT report the daily window of the interface, because that window counts the usage of the image, speech and harness capabilities rather than the usage of text model inference, and its used amount therefore stays at zero for a provider that runs text models.

ccl MUST read the total of a window from the response's `Quota` field and the used amount from its `Used` field. Either field MAY carry a number or a string in the interface's response, and ccl MUST parse either form as a decimal number.

ccl MUST report a dimension as unlimited when the interface reports a total of zero, in which case ccl MUST derive no used percentage and MUST report no total, because a total of zero means there is no ceiling to derive a percentage from.

ccl MUST report the remaining amount as the difference between the total and the used amount, and MUST NOT report a negative remaining amount.

ccl MUST report the reset time of a dimension from the window's `ResetTime` field, which carries a Unix millisecond timestamp.

ccl MUST NOT report a dimension for a window whose total cannot be parsed as a number, and MUST NOT treat an unparsable amount as zero, because zero is a conclusion about the amount while an unparsable amount means the amount is unknown. A window whose amount cannot be parsed MUST NOT discard the other windows of the same response.

ccl MUST treat a response that carries no `Result` object as a failure, because that means the interface answered with a shape ccl does not know.

ccl MUST treat an HTTP 429 as a rate limit rejection, so that the recorded wait applies to it.

ccl MUST report the interface's own failure reason in the error message, so that a rejected credential can be told apart from a rejected signature and from an unreachable interface.

A failure MUST leave the previously recorded quota of that provider in place, so that a changed response shape does not discard the quota that was already known.

#### Scenario: the windows become dimensions
- **WHEN** the quota interface returns a five hour window of quota `10000` and used `328.5542`, a weekly window of quota `35000` and used `328.5542`, and a monthly window of quota `100000` and used `328.5542`
- **THEN** ccl reports three dimensions whose durations are 5 hours, 7 days and 30 days, whose totals are 10000, 35000 and 100000, and whose used amounts are all 328.5542

#### Scenario: the daily window is not reported
- **WHEN** the quota interface returns a daily window whose used amount is `0`
- **THEN** ccl reports no dimension for the daily window

#### Scenario: the quota belongs to the account rather than to the key
- **WHEN** two providers of the same account spend from the same subscription
- **THEN** ccl reports the same quota for both of them, because the interface reports the quota of the account and takes no API key as an input

#### Scenario: the amounts are read from numbers
- **WHEN** the quota interface returns a weekly window whose quota is `35000` and whose used amount is `328.5542`
- **THEN** ccl reports that window's total as 35000 and its used amount as 328.5542

#### Scenario: the amounts are read from strings
- **WHEN** the quota interface returns a weekly window whose quota is the string `"35000"` and whose used amount is the string `"328.5542"`
- **THEN** ccl reports that window's total as 35000 and its used amount as 328.5542

#### Scenario: the remaining amount is derived
- **WHEN** the quota interface returns a weekly window whose quota is `500.0` and whose used amount is `150.0`
- **THEN** ccl reports that window's remaining amount as 350

#### Scenario: an exceeded window has no negative remaining amount
- **WHEN** the quota interface returns a weekly window whose quota is `500.0` and whose used amount is `600.0`
- **THEN** ccl reports that window's remaining amount as 0

#### Scenario: a zero total means the window is unlimited
- **WHEN** the quota interface returns a five hour window whose quota is `0`
- **THEN** ccl reports that window as unlimited and derives no used percentage for it

#### Scenario: the reset time comes from the window
- **WHEN** the quota interface returns a five hour window whose reset time is `1778806800000`
- **THEN** ccl reports that window's reset time as the moment of that Unix millisecond timestamp

#### Scenario: the endpoint follows the region of the base URL
- **WHEN** the selected provider's `ANTHROPIC_BASE_URL` is `https://ark.cn-beijing.volces.com/api/plan`
- **THEN** ccl queries `https://ark.cn-beijing.volcengineapi.com/?Action=GetAFPUsage&Version=2024-01-01`

#### Scenario: an unparsable amount does not become zero
- **WHEN** the quota interface returns a weekly window whose quota is `""` and a five hour window whose quota is `10000`
- **THEN** ccl reports no dimension for the weekly window and reports the five hour window with a total of 10000

#### Scenario: the response shape changed
- **WHEN** the quota interface answers with a body that carries no `Result` object
- **THEN** ccl reports the failure and keeps the previously recorded quota

#### Scenario: the interface rate limits the caller
- **WHEN** the quota interface answers HTTP 429
- **THEN** ccl records a wait for that interface and does not query it again until the wait has elapsed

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

