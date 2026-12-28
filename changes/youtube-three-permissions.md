### Changed

- Connecting a YouTube channel asks for three permissions instead of five. `youtube.force-ssl` already covers what `youtube` and `youtube.upload` allow. Channels that are connected keep working; an entry in `OPENPOST_PROVIDER_APPS` that lists the two in `scopes` has to drop them.
