# Maintainer diagnostics

An instance can send privacy-limited diagnostic reports to its operator, so crashes and failed operations are seen and fixed. This channel is separate from product analytics: an operator's own PostHog project stays theirs, and diagnostic reports never carry user identities, sessions, or product events.

## Where reports go, and opt-out

Name the webhook of a private Discord channel of yours and the instance posts its reports there itself. PostCC has no built-in receiver and never reports to the upstream project: without a webhook or a receiver nothing is sent. To opt out completely:

```dotenv
# Prevent diagnostic reports from being sent.
OPENPOST_DIAGNOSTICS_ENABLED=false
```

Application browser test servers explicitly disable diagnostics and product telemetry. Maintainer diagnostics tests deliver to local HTTP receivers.

The environment disable always wins, stops sending, and clears pending reports. Browser reports additionally stop when Do Not Track or Global Privacy Control is set, regardless of the instance switch.

## What is reported

Reports answer "what broke, in which build, under what technical conditions":

- release and revision, browser/backend/worker surface, operation (route template, job type, or normalized location)
- normalized error code (`api_5xx`, `http_panic`, `worker_failed`, `publish_failed`, `media_failed`, `export_failed`, `startup_failed`, `browser_uncaught`, `browser_unhandled_rejection`, provider outage codes)
- provider (allowlisted platforms only), HTTP method and status, retry/attempt counts, database/storage drivers, sanitized stack frames, occurrence counts
- known error types, such as a deadline, DNS failure, refused connection, missing file, browser TypeError, or exhausted browser storage. Unknown errors omit this field.

Reports never contain user or workspace identities, post text, prompts, media URLs, credentials, raw provider responses, instance domains, request/response bodies, cookies, headers, or client IPs. Payloads are built from an allowlist; unknown fields are rejected. Browser reports include known error types and up to 24 compiled app script locations, without function names or message text. When no script location exists, they use a route template, without project IDs or usernames.

Known error types are recovered from typed errors, without reading their messages. A handler that writes a 5xx response without returning an error supplies only its HTTP method and status. The absence of an error type does not mean the request had no underlying error.

## Investigate a report

Compare the report's build with the current release and inspect changes since that version. Match its operation and UTC observation time against the reporting operator's local logs. Ask for the full local stack or error privately when the report lacks a known error type or points only to a route. An installation ID cannot identify its operator or grant access to their logs.

Counts show reporting installations with failures, not people or total self-hosted use. Quiet installations, opted-out installations, and failed deliveries are absent; one operator may run several installations.

These are privacy-limited reports, not anonymous telemetry: each installation generates a random installation ID, and the receiving infrastructure observes the connecting server's IP.

## Coverage

- Uncaught browser exceptions and unhandled promise rejections (chunk-load deployment skew is excluded; it has its own recovery).
- Unexpected API failures and panics, including Huma-generated 5xx responses the error hook never sees.
- Worker panics, failed publishing, media processing, and editor export failures, reported even when the terminal job state could not persist.
- Reports of the phone app, which come through `POST /diagnostics/report` like those of the browser. Their operation names the system and the version, such as `app/ios/1.0.0/…`.
- Startup failures (database init, migrations) through an early boundary that works without the application database.
- Expected failures (expired credentials, rate limits, provider outages) as structured codes with counts.
- Validation errors, 404s, cancellations, arbitrary console output, and application logs are not reported.

The same error is one message. Repeats within an hour only count, and one summary gives the number.

A person can send 10 reports a minute, 20 an hour, and 40 a day. When more than 30 different reports come within 10 minutes, new ones from that side are not taken for an hour: one message says so, and `POST /diagnostics/report` answers 429. Reports of people and reports of the server are counted apart. The first 30 of the server still go out; those of people that still wait are dropped.

The server's own reports go first, and those of people take half of the 120 messages an hour at most. When the queue of 256 is full, the newest report of people makes room for one of the server. A message that Discord refuses waits a minute and is given up after 15 tries. An orderly stop takes up to three seconds to deliver what waits.

Tokens and IDs of 20 characters or more in an operation, a module, or a function name become `redacted`. Shorter ones, such as a six-digit code or a username, pass, so an app must only send text that is fixed in its code. Someone who makes up a report by hand can still write single words without spaces into those fields.

Delivery never blocks application work: bounded in-memory queue, short timeouts, backoff, drop-when-full, and hourly caps. `SIGKILL` and abrupt shutdowns cannot be caught, so delivery is best-effort.

## Configuration

```dotenv
# On by default. Sends nothing without one of the two addresses below.
OPENPOST_DIAGNOSTICS_ENABLED=true
# Webhook of a private Discord channel of yours. Use the _FILE companion for a
# managed secret. Never commit this value.
OPENPOST_DIAGNOSTICS_DISCORD_WEBHOOK_URL=
# A receiver that takes the reports instead.
OPENPOST_DIAGNOSTICS_RECEIVER_URL=
# Installation identity file. The release container defaults this to the
# persistent /data volume; standalone installs may override the path.
OPENPOST_DIAGNOSTICS_STATE_FILE=/data/diagnostics-installation-id
# Public ingest endpoint for the reports of other instances. Leave it off
# unless this instance is their receiver.
OPENPOST_DIAGNOSTICS_INGEST_ENABLED=false
```

Use the `_FILE` companions (`OPENPOST_DIAGNOSTICS_DISCORD_WEBHOOK_URL_FILE`) for managed secrets. Webhook URLs never appear in logs, API responses, or the repository.

## A receiver for other instances

`POST /api/v1/diagnostics/ingest` accepts reports from any OpenPost instance when `OPENPOST_DIAGNOSTICS_INGEST_ENABLED=true`. It is unauthenticated by design (reporting instances hold no account here); protection comes from strict schema validation, a 16 KB body cap, per-installation hourly quotas, a global per-minute cap, and bounded Discord delivery. Accepted reports are forwarded to the maintainer Discord channel as embeds with the code, operation, build, occurrence count, and sanitized frames.

## User feedback

User-written feedback stays between the user and their instance operator: it is delivered only to the operator-configured `OPENPOST_FEEDBACK_DESTINATION_URL` (Discord-compatible webhook) with the operator-chosen recipient label. The Hosted service points that destination at the maintainer feedback channel. Self-hosted feedback is never copied to the maintainer.
