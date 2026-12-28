### Added

- Hosted: a row in `signup_settings` (migration 9024) opens sign-up, limits it to a number of accounts, or closes it to the waitlist while the service runs. Without the row, `OPENPOST_HOSTED_WAITLIST_ENABLED` and `OPENPOST_HOSTED_REGISTRATION_LIMIT` decide as before.

### Fixed

- Signing up through Google and other providers works while a registration limit is set and there is still room.
