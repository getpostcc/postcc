# Kick

Kick has no posts. OpenPost sends a message to the chat of the connected channel, or changes the title and category of its stream. It does not publish videos.

## Configuration

Add an entry with `"provider":"kick"`, `client_id` and `client_secret` to `OPENPOST_PROVIDER_APPS`. The callback is `https://your-domain.com/api/v1/accounts/kick/callback` unless `redirect_uri` says otherwise.

## Publishing behavior

OpenPost uses the Kick public API with OAuth 2.1 and PKCE (S256). The refresh token is replaced on every use.

- `message_type` is `message` (`POST /public/v1/chat`, sent as the user) or `stream_info` (`PATCH /public/v1/channels`).
- `category_id` applies to stream info.
- When the answer to a message is lost, the result stays unconfirmed and OpenPost does not send it again by itself. Stream info may be repeated for ten minutes, because writing the same title twice changes nothing.

Limits were checked against Kick's documentation on 2026-12-28 and live in `internal/providerlimits`.

For the connection workflow, see the [Kick self-hosting integration guide](../../../apps/docs/content/docs/self-hosting/integrations/kick.mdx).
