# Dribbble

OpenPost publishes a picture with a title as a Dribbble shot.

## Configuration

Add an entry with `"provider":"dribbble"`, `client_id` and `client_secret` to `OPENPOST_PROVIDER_APPS`. The callback is `https://your-domain.com/api/v1/accounts/dribbble/callback` unless `redirect_uri` says otherwise.

## Publishing behavior

OpenPost uses the Dribbble API v2. Access tokens do not expire, and Dribbble has no way to revoke one through the API; people remove the app in their Dribbble settings.

- Connecting checks `can_upload_shot`; an account that cannot upload is not connected.
- `POST /shots` answers `202 Accepted` with the address of the shot, which returns `404` until Dribbble has processed it.
- A larger 4:3 JPEG or PNG is scaled down in memory, up to 20 million pixels. A bigger one is refused in the composer.
- `title` is required; `tags` and `low_profile` are optional.

Limits were checked against Dribbble's documentation on 2026-12-28 and live in `internal/providerlimits`.

For the connection workflow, see the [Dribbble self-hosting integration guide](../../../apps/docs/content/docs/self-hosting/integrations/dribbble.mdx).
