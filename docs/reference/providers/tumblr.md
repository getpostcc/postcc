# Tumblr

Connect with a Tumblr OAuth app. One sign-in covers every blog of that Tumblr account.

## Configuration

Add an entry with `"provider":"tumblr"`, `client_id` and `client_secret` to `OPENPOST_PROVIDER_APPS`. The callback is `https://your-domain.com/api/v1/accounts/tumblr/callback` unless `redirect_uri` says otherwise.

## Publishing behavior

Tumblr posts use the Neue Post Format (NPF) with an OAuth 2.0 user token. The access token lasts about 42 minutes and is renewed with a refresh token, which Tumblr replaces on every use.

- `blog` picks one of the account's blogs; empty means the primary blog.
- `status` is `published`, `queue`, `draft` or `private`.
- Text longer than 4,096 characters is split into several NPF blocks, up to 1,000.
- Web addresses in the text become links, up to 100 a post. A post holds pictures or one MP4 video, not both.
- Tumblr transcodes one video at a time and refuses the next one meanwhile. OpenPost shows that reason, and the reasons for a used-up daily limit or a full queue.
- Drafts and queued posts get no link, because they have no public page.
- Tumblr offers no key against duplicates. When its answer is lost, the result stays unconfirmed and OpenPost does not send the post again by itself.

Limits were checked against Tumblr's documentation on 2026-12-28 and live in `internal/providerlimits`.

For the connection workflow, see the [Tumblr self-hosting integration guide](../../../apps/docs/content/docs/self-hosting/integrations/tumblr.mdx).
