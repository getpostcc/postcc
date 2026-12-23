# Billing And Usage Foundation

This page is for contributors changing hosted billing, entitlements, or usage accounting.

Hosted service billing uses saved plan limits and durable usage counters. The backend does not call Paddle on normal API requests.

## Temporary Hosted waitlist

Cloud defaults to `OPENPOST_HOSTED_WAITLIST_ENABLED=true`. `/register` collects only an email while social platform approvals are pending. Self-hosted instances ignore this setting. Existing users can sign in; password registration and OIDC account provisioning are closed, including an OIDC callback started before the waitlist was enabled. Existing unverified accounts can still verify their email.

`POST /api/v1/auth/waitlist` normalizes and deduplicates addresses in `hosted_waitlist_entries`. It creates no account, verification email, session, or billing record. The email and creation time are committed with a `waitlist_notification` job. The worker sends the email to `OPENPOST_BILLING_DISCORD_WEBHOOK_URL`, the same destination used for payment events, with Discord mentions disabled. Configure that secret on workers as well as web processes. Failed deliveries retry up to ten times; emails remain saved if all attempts fail. A delivery interrupted after Discord accepts it can appear twice.

Apply migration 147 before starting web and worker roles. To reopen registration, set `OPENPOST_HOSTED_WAITLIST_ENABLED=false` on all roles and restart them. This restores the plan selection and verification flow without deleting waitlist entries. Pending notifications continue to run after reopening. The temporary waitlist has no launch-mail sender or admin UI; use the stored list for the later launch announcement.

### Registration limit and preview instances (PostCC)

`OPENPOST_HOSTED_REGISTRATION_LIMIT` (Hosted only, default `0` for no limit) closes sign-up by itself once the instance holds that many accounts. From then on a visitor is offered the same waitlist, `auth/config` reports `waitlist_enabled` with `registration_full`, and `/register` says the instance is full instead of "almost ready". Nothing has to be restarted when the limit is reached.

- An account holds a place when its address is confirmed, or when it signed up within the last 24 hours and has not confirmed yet. An abandoned sign-up frees its place after a day.
- Password registration and first sign-in through a provider both check the limit under the first-user lock, so two people cannot take the last place. Confirming an address is refused once confirmed accounts alone reach the limit, which stops a late code from overfilling the instance.
- An invitee joins someone else's Workspace and is admitted past the limit, as with the waitlist.
- `waitlist.Admission` is the single rule: `Always` is the launch waitlist, `Limit` is this setting.

`OPENPOST_HOSTED_PREVIEW=true` (Hosted only) marks an instance run for trial on one machine. It lets Hosted keep media on local disk instead of requiring S3 storage; the database URL is still required. `auth/config` reports `preview`, and the sign-in pages and the sidebar tell people their data may be removed. Use it only for a single-process deployment: local media does not work across separate web and worker machines. `deploy/postcc/docker-compose.preview.yml` is such a deployment, described in [docs/postcc/preview-operations.md](../postcc/preview-operations.md).

For manual recovery after fixing the webhook configuration, select failed `waitlist_notification` jobs in the database and reset their status to `pending`, attempts to `0`, and `run_at` to the current time. Sent entries are skipped using `notified_at`. Delete an entry by its normalized email if someone asks to leave the list; a queued notification for a deleted entry is skipped.

## Current pieces

- `packages/plan-catalog/src/catalog.json`: the versioned source for hosted plan names, monthly and annual USD list prices, limits, trial length, card requirement, and amount due when the trial starts. Frontend and marketing code read it directly; `scripts/plan-catalog.mjs` generates the Go projection and checks for drift.
- `POST /api/v1/billing/purchase-choice`: creates or revalidates a signed 24-hour continuation for one canonical plan and billing period. The response carries the exact catalogue version, list price, trial, card, due-today, and expiry facts shown during signup.
- Hosted password and explicit identity-provider signup require that purchase choice. Password signup carries it through email verification; identity-provider signup validates it before redirecting and rebuilds the stored onboarding return path from the verified claims. Missing, invalid, expired, or mismatched choices fail closed and require a new pricing selection.
- `POST /api/v1/billing/welcome`: confirms the first Workspace name and exact signed purchase choice. It creates the Organization, Workspace, Owner memberships, and bound checkout attempt in one transaction. An exact retry returns the same attempt; a replay with different Workspace, plan, period, or return path fails closed.
- PostgreSQL serializes first-Workspace confirmations by user before reading the checkout attempt or membership state. Different confirmation keys for one user cannot create separate first Workspaces.
- `GET /api/v1/billing/checkout/{attempt_id}`: resumes the browser-safe checkout configuration for the authenticated user who created the attempt. It never creates another Workspace or checkout attempt.
- `GET /api/v1/workspaces/{id}/setup`: projects the current user's applicable setup guidance from the Workspace name, hosted subscription, active destinations, and scheduled or submitted Publications. It stores no separate onboarding state. Organization Owners receive the complete applicable journey; Organization administrators receive authorized billing guidance; Workspace administrators and editors receive only destination and Publication actions they may perform; viewers receive no setup steps or actions; self-hosted deployments receive no Hosted service plan or checkout steps. The composer and Settings surfaces re-read this projection after refresh and return flows.
- `entitlements.Service`: evaluates plan limits and keeps self-hosted defaults unlimited.
- `usage_counters`: monthly durable counters keyed by workspace, metric, and UTC month.
- `billing_customers`: Paddle customer mirrors keyed by organization, with no payment-card data.
- `billing_subscriptions`: current Paddle subscription snapshots keyed by organization, fenced by Paddle's `updated_at` value so an older fetch cannot replace a newer recovery state.
- `billing_checkout_attempts`: opaque OpenPost checkout attempt mapping, including the selected Paddle price, product plan, billing period, and a unique confirmation key for first-Workspace retries.
- `billing_webhook_events`: webhook event ledger for idempotent Paddle processing, including Paddle's event occurrence time and OpenPost's processing time.
- `GET /api/v1/organizations/{id}/billing/status`: returns the local subscription snapshot and current-month usage counters for an organization.
- `POST /api/v1/organizations/{id}/billing/checkout`: records an opaque checkout attempt and returns the Paddle.js environment, browser-safe client token, selected price, period price map, authenticated email, and OpenPost return URL.
- `POST /api/v1/organizations/{id}/billing/portal`: creates a fresh, short-lived Paddle customer portal session after organization-admin authorization.
- Workspace billing endpoints resolve the same organization-scoped contract for web and CLI clients. `POST /api/v1/billing/portal` accepts `purpose: "update_payment_method"` to return only the exact subscription's payment-method form.
- `POST /api/v1/billing/paddle/webhook`: verifies the raw request body and `Paddle-Signature`, stores each event once, and queues canonical reconciliation.
- Cloud mode reads `billing_subscriptions.entitlement_snapshot` for organization-scoped quota checks.
- Workspace creation checks `LimitWorkspaces` before inserting a new workspace. In cloud mode, users get a one-workspace bootstrap allowance before checkout; after a subscription is active, workspace creation uses the active organization subscription snapshot.
- Provider connection flows check `social_accounts` before inserting a new active social account. Starting a connection runs the same check, except when the Workspace already has an active account on that platform: that start may be a reconnection, which adds nothing (`ensureCanStartPlatformConnection`). The accounts page reads the allowance, says when the limit is reached and disables new connections (`account-limit-notice.svelte`).
- Workspace invitation creation checks `team_members` before issuing a link. The check counts active members plus non-expired pending invitations so a plan cannot over-reserve seats.
- Media uploads check `media_bytes_uploaded_monthly` and `media_bytes_stored`; successful new uploads increment monthly uploaded-byte usage.
- Scheduled single posts and threads check `scheduled_posts_monthly` before inserting posts or jobs; successful scheduled creates increment monthly scheduled-post usage.
- The publishing worker admits `provider_write_calls_monthly` through an atomic counter update before dispatch. Finite `published_posts_monthly` limits reserve one unit per logical provider write in `monthly_usage_reservations`, atomically with dispatch admission. Acceptance commits the unit; a definite failure returns it. Pending and ambiguous writes retain their unit, and retries and reconciliation reuse the original receipt. These finite counters include unresolved reservations. Unlimited publishing records successful posts after provider acceptance.
- When cloud mode has X configured, the publisher creates a durable cost reservation before each X post-create request. It classifies posts with and without URLs using operator-configured prices, then atomically checks confirmed cost plus reservations against a per-workspace monthly safety limit.
- A confirmed provider success turns the reservation into an immutable estimated-cost event. A definite provider error releases it. A network, timeout, response-decoding, or other ambiguous result remains reserved without being reported as confirmed billed cost.
- `provider_usage_period_counters` keeps reconciled UTC-month confirmed and reserved totals for fast workspace-visible reads. Startup reconciliation rebuilds the open month from immutable events and active reservations; bounded pruning never removes open-month events or reservations.
- Provider cost estimates are separate from product subscriptions and entitlement counters. They are a guardrail, not an invoice. X pricing and the X Developer Console remain authoritative.
- Self-hosted mode never installs a provider-cost policy, so these counters cannot block self-hosted publishing.

## Free plan (PostCC)

Hosted sets `OPENPOST_HOSTED_FREE_PLAN_ENABLED` (default `true` in cloud mode). An organization without an `active` or `trialing` subscription then runs on the free plan instead of being refused. Set it to `false` to restore the subscription requirement. Self-hosted instances stay unlimited.

- The plans, set on 2026-12-21: Free (3 accounts, 30 posts a month, 60 after the starter tasks, 1 member, X left out), Starter at $19 a month (5 accounts, 1 member), Pro at $59 (20 accounts, 3 members) and Team at $99 (50 accounts, 10 members). Paid plans set no monthly post limit, so their `limits` leave `scheduled_posts_monthly` out. Paying for a year costs $180, $564 and $948. The plan IDs are older than the names: `founder` is Starter, `team` is Pro, `agency` is Team. The public website (`apps/site`) quotes the same numbers and has to be changed with the catalogue.
- `add_ons` in the catalogue records what can be added to a paid plan each month: one account for $4 on Starter and Pro, and one member with five accounts for $9 on Team. Nothing sells them yet; they are there for the checkout work.
- The free plan's limits are `free_plan` in `packages/plan-catalog/src/catalog.json`; `scripts/plan-catalog.mjs` generates the Go copy and `billing.FreePlan()` returns it. A limit the plan leaves out is unlimited.
- `allowance_grants` (migration 9002) raises one limit of one organization: a completed starter task (`source = task`) or an instance administrator's adjustment (`source = admin`). The unique index on organization, source, source key and limit is what stops a reward from being collected twice. A grant with `expires_at` stops counting at that time and stays as a record.
- `entitlements.SubscriptionService.WithFreePlan` applies both: free limits plus the grants that have not expired. Grants count only on the free plan. A paid plan's limits come from its subscription snapshot.
- Signing up needs no plan and no card: `auth/config` reports `purchase_choice_required: false`, and the first Workspace is created with `POST /workspaces` under the one-Workspace bootstrap allowance. Choosing a plan is no longer a setup step.
- Cloud mode starts without any Paddle setting, so the service can run before payment is set up. A partly filled set of Paddle settings is still a startup error, and checkout answers `503` until all of them are present.
- `GET /api/v1/workspaces/{id}/allowance` reports the plan in force with limits, granted amounts and usage for monthly posts, accounts, members and stored media. Every member of the Workspace can read it.
- An instance administrator adjusts one organization's free limits with `PUT /api/v1/admin/users/{user_id}/allowance-grants/{limit_key}` (the user's personal organization, as for the plan override). There is one adjustment per limit: a new amount replaces it, zero removes it, and `expires_at` makes it temporary. `GET /api/v1/admin/users/{user_id}/allowance-grants` lists every grant on record. On a hosted instance, Settings → Users offers **Adjust allowance** on each row (`instance-user-allowance-dialog.svelte`); it reads through `userAllowanceGrantsQueryOptions` and sends only the limits that changed.
- One person holds one free organization: a second `POST /workspaces` is refused with 402 by the bootstrap allowance, and an organization's final Workspace cannot be deleted. Deleting the organization and creating another does not start over. `allowancecarry.Keep` (called by `organizationdeletion`) records the organization's grants and this month's usage counters under its creator and its Owner (`carried_allowance_grants`, `carried_usage`, migration 9008), and `allowancecarry.Restore` (called by `workspaceprovisioning.Create`) moves them into the next organization that person creates, expired grants included, so a trial is not earned twice. The rows hold numbers only and are removed with the user's account. Not covered: a deleted account that signs up again, and one person using several email addresses.
- `OPENPOST_APP_E2E_FREE_PLAN=true` applies the free plan outside cloud mode for browser tests and local checks. Never set it in production.
- A lapsed subscription (`past_due`, `canceled`, `paused`) falls back to the free plan. Nothing is deleted; the organization cannot add beyond the free limits until it pays again.

The free plan counts whole posts with `publications_monthly`, not scheduled posts:

- The publisher reserves one unit at a post's first provider write, in the same locked transaction as dispatch admission, under the receipt key `publication:<id>` in `monthly_usage_reservations`. Every other destination and thread entry of the post finds that receipt and costs nothing.
- After each write the receipt is settled from all of the post's publish attempts: any accepted write commits the unit; when every attempt so far definitely failed, the unit is returned; a write in flight or with an unknown outcome keeps it held. A retry after a returned unit reserves again.
- Queuing a post (schedule or publish now) first checks that posts that went out in the run month, posts already waiting for it, and this one fit the limit, and answers `402` with `Monthly post limit reached` otherwise. This check spares the person a failure at publish time; the publisher's reservation is the authority. A post stopped at dispatch fails with the `billing_required` kind and `deliveryfailure.MonthlyPostLimitMessage`.
- Canceling a queued post costs nothing, because nothing is charged before the first write. The month is the UTC month of the write.

### Accounts beyond the plan and the sign-up trial

A team can end up with more connected accounts than its plan includes: a trial ended, a subscription lapsed, or an administrator lowered a limit. Nothing is disconnected or deleted.

- `entitlements.PausedAccounts` decides which accounts the plan covers: the active accounts of the Workspace in the order they were connected, up to the limit. The rest are paused. Removing an account or raising the limit covers the next one again; there is no stored paused state.
- Queuing a post to a paused account answers `402` with `Paused accounts: <names>` (`requireCoveredAccounts`). The publisher makes the same check before anything is charged or sent (`requireCoveredAccount`), so a post that was scheduled earlier fails with the `billing_required` kind and `deliveryfailure.AccountPausedMessage`, and its other destinations go out.
- `GET /accounts` marks each paused account with `paused_by_plan`. The account page shows a **Paused** badge and says how many are paused in the limit notice.

Every new organization on the free plan gets the limits of a paid plan for its first days: 14 days of Pro by default, which is `purchase_terms` in the plan catalogue (`trial_days`, `trial_plan`, `card_required: false`). `OPENPOST_HOSTED_TRIAL_DAYS` changes the days and `0` turns the trial off; `OPENPOST_HOSTED_TRIAL_PLAN` names another plan (`founder`, `team` or `agency`). The trial needs no card and charges nothing. The server's defaults are literals in `config`, held to the catalogue by a billing test.

- `signuptrial.Start` runs in `workspaceprovisioning.Create` after `allowancecarry.Restore`. It writes `allowance_grants` rows with `source = trial` (migration 9013), the plan ID as source key and one shared `expires_at`. They lift connected accounts and members to the paid plan's numbers. What the paid plan does not limit at all (monthly posts, X) is lifted with a grant of `entitlements.UnlimitedGrant`, which removes the limit while it runs; `entitlements.Plan.Lifted` names such limits. Workspaces and storage stay at the free plan's, because what was created under a larger limit would have nowhere to go afterwards.
- A person gets one trial. A second organization of the same person gets none, and the grants follow the person through a deleted organization or account like every other grant, so the trial runs on to its original end and never starts again.
- When the trial ends the grants stop counting and the free plan's limits apply. Accounts beyond them are paused as described above.
- `GET /api/v1/workspaces/{id}/allowance` reports a running trial as `trial` (`plan_id`, `ends_at`). The plan page and the sidebar show it, and the MCP `get_allowance` tool includes it.
- Starter task rewards are paid during the trial too: a reward for a limit the trial has lifted is granted at once and is there when the trial ends.
- X is not part of the free plan (`platform_x: 0` in the catalogue, `entitlements.LimitPlatformX`), because X charges for every post. Starting an X connection on such a plan answers `402`. An X account connected during a trial or on a paid plan is paused afterwards with the reason `platform`, like an account beyond the limit; `GET /accounts` reports `paused_reason` (`account_limit` or `platform`).

### Starter tasks and the weekly goal

`services/startertasks` is the first week of an organization: seven tasks in a fixed order (first draft, first account, first post, weekly goal, a post translated into another language, second platform, three posts within seven days). Home shows them as one card. An instance without AI configured cannot translate, so it leaves that task out and has six. An organization that says a team uses it has one more, "invite a colleague".

- Nothing records that a task is done. `startertasks.Load` reads completion from the organization's posts, accounts, weekly goal and translation count (`post_translations_monthly` in `usage_counters`), across all of its Workspaces. A paid reward keeps its task done afterwards, even when the account that finished it is removed.
- On the free plan (`entitlements.Plan.Free`) a task unlocks on its day, counted from the organization's creation in the Workspace's time zone, and has a reward. A task finished early pays on its day. Off the free plan the same list is a plain guide: every task is open at once and none pays.
- `GET /api/v1/workspaces/{id}/starter-tasks` is a pure read. `POST /api/v1/workspaces/{id}/starter-tasks/rewards` pays every pending reward as `allowance_grants` rows with `source = task` and the task key as source key, and reports the tasks it paid. Home calls it when a read shows a pending reward; the unique index makes a second call pay nothing.
- A reward adds to one limit for good. The six tasks every organization has add 5 posts a month each, which takes the free plan from 30 to 60. The translation task adds 10 AI actions a month instead, so the posts end at 60 on an instance with or without AI. No task adds an account, and none gives a trial: the trial comes with signing up.
- After signing up, a Workspace admin can say what the organization mostly posts and whether one person or a team uses it (`starter_profiles`, migration 9005; `PUT /api/v1/workspaces/{id}/starter-profile`). Both answers are optional, and saving empty answers records that the questions were skipped. Home asks in the organization's first week. The kind of content decides the platforms a first post is marked for before any account is connected.
- The free plan has one member, so a team could never invite anyone. The invite task's seat is therefore prepaid: `startertasks.SaveProfile` grants it when a free organization says it is a team, and the task stays open until an invitation is sent or a second member is active. The seat stays when the answer changes later.
- A Workspace admin skips a task or puts it back with `PUT /api/v1/workspaces/{id}/starter-tasks/{task_key}/skip` (`starter_task_skips`, migration 9004). A skipped task pays nothing.

### Where the limits are shown

`GET /api/v1/workspaces/{id}/allowance` lists monthly posts, accounts, members, AI actions and media storage with their usage. On the free plan Home shows the posts left this month, the sidebar repeats it on every page, and **Settings → Plan and usage** lists every limit (`FreePlanSettings.svelte`; any other plan gets the billing page there). Plan limits are decimal, so that page formats storage with the `si` base. The plan page is hosted-only like the billing page. It has no upgrade action until paid plans are on sale.

The hourly reminder sweep (`notifications.RunPlanNudgeSweep`) tells a Workspace's admins and editors about two things. `allowance_low` is sent once when the last fifth of the month's posts is reached (at least one post) and once when the month is used up, in the app and by email. `week_unplanned` is sent once a week, in the app only, on the third morning of a week with nothing planned, to Workspaces that published in the last 28 days. `workspace_nudges` (migration 9006) holds one row per Workspace, kind and period, written before the notification, so a reminder is never repeated after its job rows are pruned. Home lists the same low or used-up month in its attention block.

### Published video files

The free plan sets `published_video_days` (30 in the plan catalogue). It is a period, not a counted limit: the allowance endpoint reports it as `published_video_days` beside the items, and the free plan's page says it under the storage row. The daily `media_cleanup` job reads it from the Workspace's plan and calls `medialifecycle.TrashPublishedVideos`, which moves a video to the trash once the last published post that used it is that old. A file stays when it is a favorite, has a tag or sits in a collection, was used or restored within the period, or a draft, scheduled or queued post still refers to it. The trash keeps it for the usual seven days, and restoring it starts the period again. The post and its results are not changed. A plan that leaves the period out, and every self-hosted instance, keeps its files.

A file added on the publish page is `temporary` until its post is published; then `medialifecycle.KeepForPublication` makes it a library file, so this rule is the only one that takes a published video away. Copies made for one platform (`image_fit`, `image_optimization`, `text_card`) stay `temporary` and out of the library, and live as long as their post.

### AI actions and translation

The free plan includes `ai_actions_monthly` AI actions a month (20 in the plan catalogue). `PostBuilderHandler.admitAIAction` checks it before a model call and answers 402 when the month is used up; `countAIAction` counts a call that gave the author something: a built post, a suggestion, a shortened text that changed, a translation. A plan that leaves the limit out is not counted against. Hosted paid plans do not define it yet.

`POST /api/v1/post-builder/translate` translates up to eight pieces of copy in one model call so a title and its description stay consistent, and saves nothing. `postgeneration.TranslationLanguages` lists the target languages; it has to include every language a destination offers for its other-language versions (`localizedcopy.Languages`), and a test holds that. The web app uses it in two places: **Translate** under the text on the simple publish page replaces the text, each account's own version of it and the titles, with one Undo; **Fill in with AI translation** in a destination's other-language versions fills one version from the main title and description and leaves its link alone.

`services/publishingrhythm` keeps the weekly goal (`workspace_weekly_goals`) and the streak pauses (`workspace_streak_pauses`, both migration 9003). The streak is never stored: it is the run of weeks, in the Workspace's time zone and first weekday, with at least one post that reached a destination. A paused week without a post is passed over; a streak waits four weeks in a row at most, and a pause begins with the next week when the current one already has a post. Setting a goal with `plan_times` gives a Workspace without posting times one slot per goal post. Endpoints: `GET /workspaces/{id}/rhythm`, `PUT /workspaces/{id}/weekly-goal`, `PUT /workspaces/{id}/streak-pause` (the last two for Workspace admins).

## Hosted X cost guardrail

The X guardrail is active only when both conditions are true:

1. `OPENPOST_EDITION=cloud`
2. An X adapter is configured

Publication reservations use a hashed key derived from the workspace, durable job execution, subject, and request phase. Analytics reservations use a fresh request key after checking the stored daily cadence.

Tagged-user resolution reserves the X user-read cost before looking up deduplicated, uncached handles. Cached handles and numeric IDs do not trigger reads. Lookups use the same user-read price as analytics. Partial or ambiguous responses keep the reservation as unresolved exposure.

All reservations store the provider, priced operation, units, unit price, estimated cost, and UTC occurrence time. They do not store post text, provider tokens, or provider response bodies.

The default per-workspace budget is $5.00 per UTC month. A request that would make confirmed cost plus reservations exceed the budget is rejected before the provider call. `0` blocks all hosted X publishing and analytics reads. Prices and budgets use millionths of a US dollar so calculations stay integer-only:

- `OPENPOST_X_MONTHLY_BUDGET_MICROUSD=5000000`
- `OPENPOST_X_POST_CREATE_COST_MICROUSD=15000`
- `OPENPOST_X_POST_CREATE_WITH_URL_COST_MICROUSD=200000`

Analytics estimates use $0.005 per requested post and $0.010 per requested user, reviewed against the [X pricing catalogue](https://docs.x.com/x-api/getting-started/pricing) on October 10, 2026. The estimate does not assume the app-owner discount or best-effort UTC-day deduplication. Account and post reads use a daily cadence, including manual refresh. Posts stop routine collection after seven days. Partial responses and transport failures retain the full reservation as unresolved exposure. Permission, readiness and feature gates run before reservation and provider I/O.

Review these prices when X changes its pay-per-use catalog. OpenPost exposes confirmed cost estimates and unresolved reserved exposure under **Settings → Organization → Plan & usage**. Reserved exposure protects the safety limit after an ambiguous result, but it is not presented as billed cost. X pricing and the X Developer Console remain authoritative.

## Monthly metrics

Initial metrics match the production-readiness plan:

- `scheduled_posts_monthly`
- `published_posts_monthly`
- `media_bytes_uploaded_monthly`
- `media_bytes_stored`
- `provider_write_calls_monthly`
- `publications_monthly` (free plan: whole posts that went out)
- `social_accounts`
- `workspaces`
- `team_members`

## Next enforcement points

- Approval workflows, shared calendars, or other future team-only features should use the same entitlement service instead of checking plan IDs directly.

## Paddle configuration

Hosted/cloud deployments need the complete set below. Set it in the backend process environment or through **Settings → Instance → Configuration → Billing** - this is the single runtime location. In local devenv, use `apps/server/.env`; in Docker/production, use the backend container environment. Bare `PADDLE_*` without the `OPENPOST_` prefix is never consumed and triggers a startup warning that lists the ignored names without printing values. An instance administrator can intentionally override an existing environment value; the screen names the environment source and labels the override before and after saving. Database-backed secrets are encrypted and write-only, and every saved change requires a server restart. In cloud mode the backend validates all required Paddle variables at startup and fails with the exact missing `OPENPOST_PADDLE_*` names without printing secret values.

This integration replaces Whop billing. Before upgrading an existing cloud deployment, create the Paddle products and prices, configure the notification destination at `/api/v1/billing/paddle/webhook`, and migrate each active customer to a Paddle subscription. OpenPost keeps old Whop subscription rows as historical data, but only Paddle subscriptions grant cloud entitlements after this release.

- `OPENPOST_PADDLE_API_KEY`
- `OPENPOST_PADDLE_ENVIRONMENT`
- `OPENPOST_PADDLE_CLIENT_TOKEN`
- `OPENPOST_PADDLE_WEBHOOK_SECRET`
- `OPENPOST_PADDLE_CHECKOUT_RETURN_URL`
- `OPENPOST_PADDLE_FOUNDER_MONTHLY_PRICE_ID`
- `OPENPOST_PADDLE_FOUNDER_ANNUAL_PRICE_ID`
- `OPENPOST_PADDLE_TEAM_MONTHLY_PRICE_ID`
- `OPENPOST_PADDLE_TEAM_ANNUAL_PRICE_ID`
- `OPENPOST_PADDLE_AGENCY_MONTHLY_PRICE_ID`
- `OPENPOST_PADDLE_AGENCY_ANNUAL_PRICE_ID`

`OPENPOST_PADDLE_ENVIRONMENT` must be exactly `sandbox` or `production`. The API-key and client-token prefixes must match the selected environment, which prevents a sandbox browser from sending a checkout to the live catalog or the reverse.

`OPENPOST_PADDLE_CHECKOUT_RETURN_URL` is the OpenPost checkout completion URL. It normally points to `/checkout?status=success`; OpenPost then waits for the signed webhook and local subscription reconciliation before granting access.

Checkout endpoints return `503` when Paddle is missing required configuration such as `OPENPOST_PADDLE_CLIENT_TOKEN`, an explicit environment, or a monthly/annual price ID. User input errors, such as an unknown OpenPost plan ID, remain `400`.

## Billing data and portal boundary

The billing status API reads the local Paddle subscription and customer mirrors plus OpenPost usage counters. It returns the billing contact only when a Paddle customer snapshot contains an email. It does not synthesize missing plan, status, date, limit, contact, or amount facts. OpenPost has no dedicated payment-method, card, invoice, or receipt records. Raw provider payloads remain available for reconciliation and audit, but the product does not parse them into locally managed payment methods or invoice documents.

Portal requests accept `manage`, `update_payment_method`, `cancel_subscription`, `invoices`, or `billing_details`. Paddle currently returns purpose-specific subscription URLs for payment-method updates and cancellation. The service verifies that such a URL belongs to the local subscription. Invoices and billing details use Paddle's general portal because Paddle does not expose purpose-specific URLs for them. A missing exact link also falls back to the general URL. The response reports `used_generic_fallback`, and every request creates a new temporary session whose URL is not persisted.

The browser sends only the opaque checkout attempt ID in Paddle custom data. It initializes Paddle.js with the server-selected environment, asks Paddle `PricePreview` for localized totals, and mounts Paddle's one-page inline checkout directly in the standalone OpenPost checkout page. OpenPost owns the surrounding plan summary, responsive layout, loading and error states, and a contrast-safe light payment canvas; Paddle continues to own the sensitive payment fields and final localized totals.

Set both the minimum and maximum quantity to `1` on every Paddle plan price. OpenPost subscriptions are workspace plans rather than per-seat line items, so allowing Paddle's default maximum of `100` exposes an invalid quantity stepper at checkout.

Webhooks may be duplicated or arrive out of order. The worker therefore retrieves the current Paddle customer, subscription, or completed transaction before writing local mirrors. Event `occurred_at` is retained for delivery audit, but it never overrides a newer canonical subscription snapshot. The subscription mirror applies only a strictly newer Paddle `updated_at` value; an identical snapshot is an idempotent no-op, and conflicting payloads with the same provider version fail closed.

## Failed-payment recovery

Paddle changes an automatically collected subscription to `past_due` after a failed payment and runs the recovery schedule configured for the Paddle account. OpenPost does not invent a payment deadline because retry timing and the final action can differ by account. It records when the current canonical `past_due` state began, restricts paid-plan actions immediately, and shows the issue to every affected organization member.

Organization owners and admins can start recovery in one action. OpenPost creates a new Paddle portal session for each click, requests links for the exact local subscription, and verifies that Paddle returned the same customer. It returns the exact temporary `update_subscription_payment_method` URL when Paddle provides one, or the new general portal URL as a safe fallback. The URL is never stored. Members without billing permission see the same account-wide state and are told to contact an organization owner or admin.

Paddle remains the source of truth after the payment method changes. The notice stays visible until a signed webhook job fetches a strictly newer canonical subscription with `active` status. That recovery clears `past_due_since` and restores paid-plan access. A stale or repeated `past_due` event cannot reinstate the failure after the newer active snapshot has been saved.

See Paddle's documentation for [`past_due` subscription recovery](https://developer.paddle.com/webhooks/subscriptions/subscription-past-due/), [webhook delivery and ordering](https://developer.paddle.com/webhooks/about/how-webhooks-work/), and [temporary payment-method portal links](https://developer.paddle.com/build/subscriptions/update-payment-details/).

Access is granted only for `active` and `trialing` subscriptions. A scheduled cancellation keeps access while Paddle still reports one of those states. `past_due`, paused, and canceled subscriptions do not grant paid-plan access. API handlers consume the local snapshot only.

See the [canonical Hosted service pricing](https://openpo.st/pricing) for current plan names, prices, trial terms, and limits.

## Hosted packages

The catalogue's plans, prices and limits are in the "Free plan (PostCC)" section above: Free, and Starter, Pro and Team at $19, $59 and $99 a month or $180, $564 and $948 a year. The internal plan IDs stay `founder`, `team` and `agency`, with the `OPENPOST_PADDLE_FOUNDER_*`, `OPENPOST_PADDLE_TEAM_*` and `OPENPOST_PADDLE_AGENCY_*` configuration names. The legacy plan IDs `starter` and `pro` are no longer selectable.

An organization pays one subscription. Starter includes one Workspace, Pro three and Team ten. The limits on what an organization holds at one time (connected accounts, members, stored media) are counted across all of its Workspaces: Pro has twenty accounts in all, wherever they are connected. `entitlements.PlanWorkspaces` names the Workspaces that count together, and `entitlements.AccountsInUse`, `workspaceteam.SeatsInUse` and `medialifecycle.StoredBytes` count over them. A mutation that takes a place holds `entitlements.LockPlanUsage` after its Workspace lock, so two Workspaces cannot both take the last one. Active members and outstanding invitations consume the member places, including the owner; a person in several Workspaces takes one place, and inviting someone who already has a place needs no free one. Of more accounts than the plan includes, the ones connected first in the organization stay in use and the later ones are paused. Monthly counts (posts, AI actions, uploaded bytes) stay with each Workspace. Paid plans set no monthly limit on posts. Annual billing does not combine monthly allowances. AI writing has no separate invoice or credit pack. There is no automated usage billing; the X publishing safety budget remains separate from subscription limits.

### Changing a paid plan (PostCC)

A paying organization changes plan or billing period on its existing subscription, from the plan page (`PlanChangeDialog.svelte`). `POST /billing/plan-change/preview` and `POST /billing/plan-change` take a Workspace or organization, a plan and a period, and need the standing a checkout needs. The service is `billing.PreviewPlanChange` and `billing.ChangePlan` (`services/billing/plan_change.go`).

- Paddle applies every change at once and has no "at the end of the period" for plan changes. Both calls send the subscription's one item replaced, with `proration_billing_mode: prorated_immediately`: Paddle credits the unused time on the old price, charges the rest of the period on the new one (a whole new period when the billing interval changes), and collects the difference now or keeps it as credit toward later bills. Credit is not paid out.
- The amounts the customer sees before confirming are Paddle's own preview (`update_summary.result`, `recurring_transaction_details.totals.total`, `next_billed_at`), never a local calculation.
- The change is sent with `on_payment_failure: prevent_change`, so a declined card leaves the plan as it was.
- A refusal has a reason the page words: `no_subscription`, `same_plan`, `past_due`, `cancellation_scheduled`, `not_active`, `payment_declined`, `renewal_due` (Paddle refuses changes within 30 minutes of a bill). The preview answers 200 with `blocked`; the change answers 409 and names the reason in `errors[0].message`. Paddle's other failures answer 502 and stay in the log.
- A checkout binds a subscription to the plan that was paid for, and the first reconciliation still requires the checkout's exact price. Once bound, the plan in force is the one whose price Paddle bills (`planInForce`): that is how a change made here, and its later webhooks, reach `billing_subscriptions`. A price that is none of the plans' is refused. `ChangePlan` reconciles Paddle's answer itself, so the new limits hold before the webhook arrives.
- The preview lists what the organization holds beyond the new plan (`over`), counted across its Workspaces as the limits are. Accounts beyond the limit are paused, the ones connected last. Members, Workspaces and stored media stay as they are and none can be added until the organization is within the limit: after a downgrade an organization can therefore keep more members and Workspaces than its plan sells. That gap is open.
- `billing/status` reports `billing_period`, derived from the subscription's price.

### Add-ons (PostCC)

A paid plan can hold more of one thing, bought by the unit: extra accounts on Starter and Pro, extra members on Team (each member brings five accounts). The catalogue's `add_ons` own the unit prices for both periods, what a unit adds, the plans that offer it and each plan's cap (`max_quantity`; a plan left out is bound by the technical ceiling of 100, `billing.AddOnQuantityCeiling`). A plan offers at most one add-on.

- Units are a second item on the same Paddle subscription, with the units as its quantity (`services/billing/addons.go`). There is no second subscription and no table: reconciliation reads the item, stores the plan's limits raised by the units as the entitlement snapshot's `limits`, and records `add_on: {key, quantity}` beside them. Everything that reads limits therefore sees the units, and they lapse with the subscription.
- Buying and reducing units is a plan change that names the plan in force with `add_on_quantity`, so it has the same preview, proration, refusals and declined-card behavior. Left out, the units held are kept where the plan moved to offers the same add-on, clamped to its cap, and dropped otherwise; the preview answers the units that will be held.
- Paddle bills every item of a subscription on one interval, so the add-on price follows the plan's period. The four price IDs (`OPENPOST_PADDLE_ADDON_ACCOUNT_*_PRICE_ID`, `OPENPOST_PADDLE_ADDON_MEMBER_*_PRICE_ID`) are optional: without the one for a subscription's period, `billing/status` reports the add-on as not `available` and the page offers none. The Paddle prices must allow the quantities (1 to 30 for accounts, 1 to 100 for members).
- `billing/status` reports `add_on` (key, units held, cap, availability) for a provider subscription whose plan offers one. A plan an administrator granted has no subscription to bill units on.

PostCC gives the trial itself: 14 days of Pro from sign-up, without a card (`signuptrial`). The Paddle prices therefore carry no trial, and a checkout is a payment. A subscription takes the place of a running trial at once: the organization gets the plan it paid for, also when that is smaller than the trial's.

A team on the free plan chooses a plan on its plan page (`PlanUpgrade.svelte`), which opens `/checkout?plan=…&billing_period=…`. That page starts the attempt with `POST /api/v1/billing/checkout`, mounts Paddle's form, and after the return waits for the signed webhook before it says the plan is active. Without the Paddle settings the plan page only links to the price list.

When releasing the catalogue, create six matching Paddle prices with the listed USD amounts, monthly or annual recurrence, no trial, and quantity fixed to one. Update the six configured price IDs before accepting purchases. Existing Paddle prices do not change when the JSON catalogue changes. Confirm each checkout's displayed and charged amount in Paddle sandbox before production rollout. A new catalogue version invalidates signed purchase choices from earlier versions. No subscription migration runs automatically; roll back the catalogue and the price configuration together when reverting. To walk the flows locally without a Paddle account, use `scripts/postcc/paddle-standin.ts`.
