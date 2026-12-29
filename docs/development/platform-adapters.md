# Platform Adapters

This page is for contributors adding or changing a provider adapter.

Provider integrations live under `apps/server/internal/platform/`.

## Current adapters

- `x.go`
- `mastodon.go`
- `bluesky.go`
- `linkedin.go`
- `threads.go`
- `facebook.go`
- `instagram.go`
- `tiktok.go`
- `youtube.go`
- `discord.go`

Publishing uses the base `platform.Adapter`. Other features use optional interfaces:

- `AnalyticsAdapter` reads account and post results.
- `CommentAdapter` and `EngagementAdapter` read and manage comments.
- `MessagingAdapter` reads account inboxes after a workspace editor turns sync on.
- `AccountSelectionAdapter` lets a user choose a Page, Instagram account, or YouTube channel after OAuth.
- `AuthorizationGrantDescriber` identifies the non-secret provider project and execution mode that issued a credential.

Keep these interfaces separate. A network can support publishing without supporting every read or moderation action.

## Asynchronous publication and recovery

Upload completion, processing readiness, and publication confirmation are separate provider states. Follow the endpoint's protocol when deciding which state permits the next write. Facebook Reels and video Stories finish the upload before processing begins; Instagram and Threads containers process before publication.

Checkpoint provider-issued receipts through `PublishRequest` and the durable `services/providerwrite` owner. Implement `PublishResumer` for resumable compound writes or `PublishRequestReconciler` and `PublishReconciler` for read-only confirmation. Check provider-confirmed publication before replaying a finalization step from an older checkpoint. A finish acknowledgement or completed upload alone never proves publication.

Automatic publication reconciliation ends 24 hours after the original send, using the persisted `sending_started_at` or the legacy attempt's `created_at`. Polls and worker restarts do not extend that window. TikTok inbox delivery waits for the user and has a 30-day window, matching native-import identity deferral. Provider-owned schedules are exempt from the processing window. Expired outcomes require manual resolution, retain their provider receipts, and never authorize a new upload or publication automatically.

Pending publication checks keep posts and variants in `publishing`; they do not emit failure or retry lifecycle events. Confirmed failures and exhausted reconciliation produce actionable errors.

A provider that takes a cover, captions or a playlist entry only after it has the post reports each of them through `UploadMediaRequest.LeaveOutExtra` and `ResumableMediaUploadState.Extras`. One that fails never fails the post: people would publish it again. The rendition keeps it in `missing_extras`, and the `rendition_extras` job adds it later through `platform.ExtrasAdder`, which must not be able to create a post and must look before it adds. YouTube is the first adapter with it. A person can ask for three tries an hour for each destination, because everybody on the server shares the platform's daily quota; asking never moves a try that already waits. Every YouTube request of the process is counted in the units of Google's price list (`platform/youtube_quota.go`, `platform_quota_days`). Once four fifths of `OPENPOST_YOUTUBE_DAILY_QUOTA` are used, or YouTube says that the day is spent, adding extras waits for YouTube's next day (`services/platformquota`) and `waits_until` says when; comments and results keep the rest. Only an answer of the platform counts as a refusal. A file or row PostCC cannot read itself is tried again. The app words the reason codes of `deliveryfailure/extras.go` in `apps/web/src/lib/missing-extras.ts`.

Meta can refuse an Instagram `media_publish`, or fail its container, after it has put the post live. Before the adapter reports such a failure it reads the account's recent media, or its Stories, and counts the delivery as published when exactly one post matches the caption and type and went live after this publish began (`instagram_sent_post.go`). It never sends again, and two matches are no match. A post that another delivery to the same provider account made, in any workspace, is not a match either (`PublishRequest.SetOtherWrites`, filled in by `providerwrite`). While another delivery that would look the same is itself unsettled, the outcome stays pending; after 24 hours it asks for a person to look, like every delivery that never settles.

YouTube upload finalization retains the uploaded video ID while publication waits for `processingStatus=succeeded` or `uploadStatus=processed`. Private and unlisted choices remain valid; an accepted future `publish_at` remains a provider schedule. X media processing makes at most three additional status reads per invocation, within one minute and the stored media expiry, then yields for durable reconciliation without repeating the upload or `FINALIZE`.

## Provider app configuration

Provider app credentials are normalized into `platform.AppConfig` before startup builds the adapter registry. Self-hosted installs can use legacy env vars or `OPENPOST_PROVIDER_APPS`; hosted/operator-managed installs can store encrypted rows in `provider_apps`.

Instance admins can manage encrypted database rows through:

- `GET /api/v1/admin/provider-apps`
- `POST /api/v1/admin/provider-apps`
- `DELETE /api/v1/admin/provider-apps/{id}`

The write API encrypts `client_secret`, never returns stored secrets, and reports `requires_restart: true` because adapter changes are applied on server startup. If `client_secret` is omitted on update, the existing encrypted secret is preserved.

## Account selection

Most providers can save a connected account directly after OAuth profile lookup. Some larger platforms need a second step:

- Facebook uses this flow to select a Page and save the Page token.
- Instagram uses this flow to select a connected Business or Creator account behind a Facebook Page.
- YouTube uses this flow to select a channel and preserve the Google refresh token.

Adapters for those providers should implement `platform.AccountSelectionAdapter` in addition to the base adapter. The OAuth callback stores encrypted pending tokens in `oauth_account_selections`, redirects with `status=selection_required`, and exposes:

- `GET /api/v1/accounts/selections/{connection_id}` for non-secret account/page/channel options.
- `POST /api/v1/accounts/selections/{connection_id}/complete` to resolve the selected option and save the final account through `AccountSaver`.

Do not store page/channel access tokens in selection options. Keep secrets in the encrypted pending token row or fetch provider-specific page tokens during `SelectAccount`.

Pending selections preserve both access-token and refresh-token expiry. The authorizing provider subject is resolved before selection so destinations created from one authorization can share the correct grant without treating a Page or organization ID as the authorizing user.

## Saved authorization grants

Migration 073 owns the `oauth_grants` table and backfills every legacy account credential without decrypting or rewriting its ciphertext. `social_accounts.oauth_grant_id` links destinations to the grant; legacy account token columns remain only for rolling-upgrade compatibility and are cleared by the migration and all current writes.

The grant records the workspace, provider, provider project, authorizing subject, instance, execution mode, scopes, both expiries, token type and version, consent and validation state, non-secret authorization evidence, refresh lease state, and revocation metadata. `AccountSaver` reuses a grant only when its normalized workspace/provider/project/subject/instance/execution authority matches the new connection. A destination reauthorized under another authority moves to a new grant without rotating credentials for its siblings.

Credential refresh is grant-scoped. `TokenManager` acquires an expiring refresh lease, calls the provider outside a database transaction, and persists rotating access and refresh tokens with a token-version compare-and-swap. Sibling requests wait for that version change instead of exchanging the same rotating refresh credential again. Revocation clears both encrypted tokens, increments the version, releases the lease, disconnects the grant's destinations, and cancels its pending refresh job. Every runtime account-to-grant lookup and sibling update also requires the same workspace, so a corrupt cross-workspace reference fails closed.

The removal APIs have intentionally different effects:

- `DELETE /api/v1/accounts/{account_id}` disconnects one destination only. It returns a conflict for the final active destination so it cannot leave an unused live grant and refresh job.
- `DELETE /api/v1/accounts/{account_id}/grant` removes OpenPost's saved credential and disconnects all destinations using it. It does not call the provider's revocation API; clients must describe provider-side revocation separately.

PostgreSQL uses the same grant-row update as the refresh/disconnect serialization point. Keep the `OPENPOST_TEST_POSTGRES_URL` concurrency tests green when changing lease, rotation, disconnect, or migration behavior.

## Provider settings and their rules

The capability catalogue in `internal/capabilities/` owns every provider setting. The web dialog, mobile readiness, API, CLI and MCP all read it, and the server validates against it. A provider whose settings need more than a few lines keeps them in its own file there (`tiktok.go`). Don't add provider-specific UI for a rule the catalogue can express. Express interactions between settings with the generic fields on `SettingDefinition`:

- `dependencies` shows a setting only while all its conditions match. `conflicts` rejects a value while any of its conditions match.
- `parent` nests a boolean under another boolean. The parent counts as on while any child is on, so posts saved before the parent existed keep their choices. Clients clear the children when the parent turns off.
- `disabled_when` with `disabled_reason` blocks turning a setting on. `option_rules` blocks one choice of a select, including choices from an `options_source`.
- `requires_any_of` with `requires_any_of_message` requires at least one listed boolean while the toggle is on.

Provider copy that must appear verbatim goes in `Capability.Notices`, placed next to a setting, beside the publish action, or after a successful publish. Its `dependencies` decide when it shows. When you retire a setting key, accept it through `legacySettingSupported` so stored posts keep validating.

## Adding a new platform

- [ ] Create `internal/platform/newplatform.go`
- [ ] Implement the publishing adapter
- [ ] Add only the optional analytics, comment, inbox, or account-selection interfaces the platform supports
- [ ] Implement `AccountSelectionAdapter` if OAuth needs page, account, or channel selection
- [ ] Implement `AuthorizationGrantDescriber` with a stable non-secret project ID and execution mode
- [ ] Register the provider in backend startup
- [ ] Add env vars to `.env.example`
- [ ] Add the frontend connect flow
- [ ] Add the platform icon
- [ ] Add provider docs
- [ ] Add tests or a manual test checklist

## Before a platform opens to customers (PostCC)

Check these against the real platform with a test account, after the code is merged and before the platform leaves the limited list:

- [ ] An account can be disconnected after its token expired and after the owner removed the app at the platform. `RevokeAuthorization` returns `ErrAuthorizationAlreadyInvalid` for a credential that is already dead; any other error reads as an outage and keeps the account connected.
- [ ] The platform's own rules for holding a token are met. Twitch, for example, wants [every token validated at least once an hour](https://dev.twitch.tv/docs/authentication/validate-tokens/) and may block an app that does not do it.
- [ ] A web address that is followed directly by Chinese punctuation or text (`https://example.com/a，然后…`) becomes a link that ends before the punctuation, in the post itself and on the link card. An adapter that marks links itself uses `linkURLPattern` and `trimURLTail` from `link_cards.go`; `TestAddressesEndBeforeTheTextThatFollows` holds the cases.

## Removing an account (PostCC)

Removing an account, or the authorization several accounts share, deletes what was read from it on every platform. `dataretention.RequestRemovedAccountPurge` records the request in `account_data_removals` (migration 9007) inside the removal transaction, and `dataretention.PurgeRemovedAccounts` deletes at once: statistics, growth suggestions, imported posts, comments, conversations with their messages, bot events, unprocessed provider inbox receipts, the cached account photo and the deprecated credential copies on the account row. Notifications and digest lines that quote a comment or a message lose the quote.

The account row stays, inactive and with its name, because the Workspace's renditions point at it. Posts, deliveries and their links stay. A comment a member answered keeps its row for the operation receipt, without the provider's identifier or any fetched text; `dataretention.RetiredIdentity` lets a reconnect find it again. The automation opt-out list stays, because it records a third party's refusal. X messaging grants and subscriptions (`x_messaging_*`) are not covered.

The hourly retention sweep (the YouTube profile sweep job) runs the same purge. It returns to a removed account until a purge has completed at least an hour after the request, so a read that was under way cannot leave a page behind. It also adopts inactive accounts that have no request, which is how a removed publishing connection is covered, and drops the request of an account that was connected again. YouTube accounts keep their own path in `dataretention/youtube.go`, which also clears video identifiers and links.

Removing an authorization revokes it at the provider only when no other live connection holds an authorization from the same person for the same provider application (`OAuthHandler.authorizationUsedElsewhere`: same provider, project, subject and instance, not revoked, with an active account). A provider withdraws a person's authorization as a whole, so revoking earlier would disconnect the other Workspace. The saved credentials of the removed connection are deleted either way.

A new table of fetched data must be added to `purgeRemovedAccount` and to the fixture in `handlers/account_data_removal_test.go`. The privacy policy, the data deletion page (`apps/site`) and the removal confirmation in the app describe this behaviour and change together.
