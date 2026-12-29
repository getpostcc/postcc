# Whop

OpenPost posts in the forums and community chats of a Whop business you run. It cannot list products and does not touch payments.

## Configuration

Add an entry with `"provider":"whop"`, `client_id` and `client_secret` to `OPENPOST_PROVIDER_APPS`. The callback is `https://your-domain.com/api/v1/accounts/whop/callback` unless `redirect_uri` says otherwise.

## Publishing behavior

OpenPost uses the Whop API with OAuth 2.1, PKCE (S256) and an OpenID Connect nonce. The access token lasts one hour, and the refresh token is replaced on every use. Whop can revoke refresh tokens only.

- `post_to` is `forum` or `chat`; `forum` holds the experience ID of a forum and `chat` the channel ID of a community chat.
- `title` and `pinned` apply to forum posts.
- Pictures are uploaded to Whop first, as public files. Once Whop reports them ready, a chat message attaches them and a forum post shows them below the text.
- A chat message carries an `Idempotency-Key`, so OpenPost can safely ask again for a day. A forum post has no such key: when its answer is lost, the result stays unconfirmed and OpenPost does not send it again by itself.

Limits were checked against Whop's documentation on 2026-12-28 and live in `internal/providerlimits`.

For the connection workflow, see the [Whop self-hosting integration guide](../../../apps/docs/content/docs/self-hosting/integrations/whop.mdx).
