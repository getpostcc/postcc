# Twitch

Twitch has no posts. OpenPost sends a message or an announcement to the chat of the connected channel, or changes the title and category of its stream. It does not publish videos.

## Configuration

Add an entry with `"provider":"twitch"`, `client_id` and `client_secret` to `OPENPOST_PROVIDER_APPS`. The callback is `https://your-domain.com/api/v1/accounts/twitch/callback` unless `redirect_uri` says otherwise.

## Publishing behavior

OpenPost uses the Twitch Helix API with a user token of the broadcaster, so it can only write to the channel that signed in.

- `message_type` is `message` (`POST /chat/messages`), `announcement` (`POST /chat/announcements`) or `stream_info` (`PATCH /channels`).
- `announcement_color` applies to announcements, `category_id` to stream info.
- A chat message Twitch answers with `is_sent: false` is reported as failed with Twitch's drop reason.
- Announcements and stream info return no ID, so they have no link.
- When the answer to a message or an announcement is lost, the result stays unconfirmed and OpenPost does not send it again by itself. Stream info may be repeated for ten minutes, because writing the same title twice changes nothing.
- Twitch [wants every token validated at least once an hour](https://dev.twitch.tv/docs/authentication/validate-tokens/) and may block an app that does not do it. The `scheduled_account_preflight` job asks `GET /oauth2/validate` for each connected account that works. A refused token is refreshed; when that is refused as well, the account has to be reconnected and its people are told.

Limits were checked against Twitch's documentation on 2026-12-28 and live in `internal/providerlimits`.

For the connection workflow, see the [Twitch self-hosting integration guide](../../../apps/docs/content/docs/self-hosting/integrations/twitch.mdx).
