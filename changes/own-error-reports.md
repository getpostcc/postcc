### Added

- Diagnostic reports can go straight to a Discord channel of the operator: set `OPENPOST_DIAGNOSTICS_DISCORD_WEBHOOK_URL` and leave the receiver empty. No public receiver has to be open. The hosted service uses it for the errors of the phone app, the web app and the server.

### Changed

- The same error is one message an hour with a count, instead of one every ten minutes and one more for every hundred repeats. A flood of different reports pauses new ones for an hour, separately for people and for the server, and one person can send 20 an hour and 40 a day. The server's own errors go first.

### Fixed

- A diagnostic report that could not be delivered is tried again instead of lost, an orderly stop delivers what still waits, and the queue no longer shrinks with every report sent.
- Tokens, one-time codes and the first part of an email address inside a code location no longer reach a diagnostic report.
