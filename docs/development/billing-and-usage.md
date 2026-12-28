# Billing And Usage Foundation

This page is for contributors changing hosted billing, entitlements, or usage accounting.

Hosted service billing uses saved plan limits and durable usage counters. The backend does not call Paddle on normal API requests.

## Temporary Hosted waitlist

Cloud defaults to `OPENPOST_HOSTED_WAITLIST_ENABLED=true`. `/register` collects only an email while social platform approvals are pending. Self-hosted instances ignore this setting. Existing users can sign in; password registration and OIDC account provisioning are closed, including an OIDC callback started before the waitlist was enabled. Existing unverified accounts can still verify their email.

`POST /api/v1/auth/waitlist` normalizes and deduplicates addresses in `hosted_waitlist_entries`. It creates no account, verification email, session, or billing record. The email and creation time are committed with a `waitlist_notification` job. The worker sends the email to `OPENPOST_BILLING_DISCORD_WEBHOOK_URL`, the same destination used for payment events, with Discord mentions disabled. Configure that secret on workers as well as web processes. Failed deliveries retry up to ten times; emails remain saved if all attempts fail. A delivery interrupted after Discord accepts it can appear twice.

Apply migration 147 before starting web and worker roles. Registration is opened and closed in the operator's console, which writes the row in `signup_settings`; the change holds at once, without a restart. Once that row exists, `OPENPOST_HOSTED_WAITLIST_ENABLED` and the limit below have no effect. Only while there is no row, set `OPENPOST_HOSTED_WAITLIST_ENABLED=false` on all roles and restart them to reopen registration, or `true` to close it. Opening it restores the plan selection and verification flow without deleting waitlist entries. Pending notifications continue to run after reopening. The temporary waitlist has no launch-mail sender or admin UI; use the stored list for the later launch announcement.

### Registration limit and preview instances (PostCC)

`OPENPOST_HOSTED_REGISTRATION_LIMIT` (Hosted only, default `0` for no limit) closes sign-up by itself once the instance holds that many accounts. From then on a visitor is offered the same waitlist, `auth/config` reports `waitlist_enabled` with `registration_full`, and `/register` says the instance is full instead of "almost ready". Nothing has to be restarted when the limit is reached.

- An account holds a place when its address is confirmed, or when it signed up within the last 24 hours and has not confirmed yet. An abandoned sign-up frees its place after a day.
- Password registration and first sign-in through a provider both check the limit under the first-user lock, so two people cannot take the last place. Confirming an address is refused once confirmed accounts alone reach the limit, which stops a late code from overfilling the instance.
- An invitee joins someone else's Workspace and is admitted past the limit, as with the waitlist.
- `waitlist.Admission` is the single rule: `Always` is the launch waitlist, `Limit` is this setting.
- A row in `signup_settings` (migration 9024, at most one) replaces both settings while the service runs: `waitlist_only` stands for the launch waitlist, `account_limit` for this limit (`0`: none). `Admission.Current` reads it at every decision, so a change needs no restart, and deleting the row gives the deployment's settings back. The operator's console writes it; the app has no screen for it.

`OPENPOST_HOSTED_PREVIEW=true` (Hosted only) marks an instance run for trial on one machine. It lets Hosted keep media on local disk instead of requiring S3 storage; the database URL is still required. `auth/config` reports `preview`, and the sign-in pages and the sidebar tell people their data may be removed. Use it only for a single-process deployment: local media does not work across separate web and worker machines. `deploy/postcc/docker-compose.preview.yml` is such a deployment, described in [docs/postcc/preview-operations.md](../postcc/preview-operations.md).

For manual recovery after fixing the webhook configuration, select failed `waitlist_notification` jobs in the database and reset their status to `pending`, attempts to `0`, and `run_at` to the current time. Sent entries are skipped using `notified_at`. Delete an entry by its normalized email if someone asks to leave the list; a queued notification for a deleted entry is skipped.

## Current pieces

- `packages/plan-catalog/src/catalog.json`: the one source for plan names, prices, limits, trial length and refund period. The web app, the website, the notices and `scripts/postcc/paddle-catalog.mjs` read it directly; `scripts/plan-catalog.mjs` generates the Go copy and checks for drift.
- `POST /api/v1/billing/purchase-choice`: creates or revalidates a signed 24-hour continuation for one canonical plan and billing period. The response carries the exact catalogue version, list price, trial, card, due-today, and expiry facts shown during signup.
- Where `purchase_choice_required` is on (never on PostCC), password and explicit identity-provider signup require that purchase choice. Password signup carries it through email verification; identity-provider signup validates it before redirecting and rebuilds the stored onboarding return path from the verified claims. Missing, invalid, expired, or mismatched choices fail closed and require a new pricing selection.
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
- `POST /api/v1/organizations/{id}/billing/checkout`: opens an order at the payment provider, records it as a checkout attempt and returns the transaction the browser shows, the trial's length, what is due today and when the first payment is due.
- `POST /api/v1/organizations/{id}/billing/portal`: creates a fresh, short-lived Paddle customer portal session after organization-admin authorization.
- Workspace billing endpoints resolve the same organization-scoped contract for web and CLI clients. `POST /api/v1/billing/portal` accepts `purpose: "update_payment_method"` to return only the exact subscription's payment-method form.
- `POST /api/v1/billing/paddle/webhook`: verifies the raw request body and `Paddle-Signature`, stores each event once, and queues canonical reconciliation.
- Cloud mode reads `billing_subscriptions.entitlement_snapshot` for organization-scoped quota checks.
- Workspace creation checks `LimitWorkspaces` before inserting a new workspace. In cloud mode, users get a one-workspace bootstrap allowance before checkout; after a subscription is active, workspace creation uses the active organization subscription snapshot.
- Provider connection flows check `social_accounts` before inserting a new active social account. Starting a connection runs the same check, except when the Workspace already has an active account on that platform: that start may be a reconnection, which adds nothing (`ensureCanStartPlatformConnection`). The accounts page reads the allowance, says when the limit is reached and disables new connections (`account-limit-notice.svelte`).
- Workspace invitation creation checks `team_members` before issuing a link. The check counts active members plus non-expired pending invitations so a plan cannot over-reserve seats.
- Media uploads check `media_bytes_uploaded_monthly` and `media_bytes_stored`; successful new uploads increment monthly uploaded-byte usage.
- The publishing worker admits `provider_write_calls_monthly` through an atomic counter update before dispatch. Finite `published_posts_monthly` limits reserve one unit per logical provider write in `monthly_usage_reservations`, atomically with dispatch admission. Acceptance commits the unit; a definite failure returns it. Pending and ambiguous writes retain their unit, and retries and reconciliation reuse the original receipt. These finite counters include unresolved reservations. Unlimited publishing records successful posts after provider acceptance.
- When cloud mode has X configured, the publisher creates a durable cost reservation before each X post-create request. It classifies posts with and without URLs using operator-configured prices, then atomically checks confirmed cost plus reservations against a per-workspace monthly safety limit.
- A confirmed provider success turns the reservation into an immutable estimated-cost event. A definite provider error releases it. A network, timeout, response-decoding, or other ambiguous result remains reserved without being reported as confirmed billed cost.
- `provider_usage_period_counters` keeps reconciled UTC-month confirmed and reserved totals for fast workspace-visible reads. Startup reconciliation rebuilds the open month from immutable events and active reservations; bounded pruning never removes open-month events or reservations.
- Provider cost estimates are separate from product subscriptions and entitlement counters. They are a guardrail, not an invoice. X pricing and the X Developer Console remain authoritative.
- Self-hosted mode never installs a provider-cost policy, so these counters cannot block self-hosted publishing.

## Sending needs a plan (PostCC)

There is no free plan. Signing up, connecting accounts, writing, planning and saving drafts work without one; the first thing that would go out to a platform needs a plan, which starts with a 14-day trial and a payment method. What the owner decided, the prices, and how to open a Paddle account are in [payments.md](../postcc/payments.md).

`entitlements.MayPublish` is the only place that decides whether a Workspace may send. It is asked twice:

- Whatever puts something into a queue asks first (publish now, schedule, retry, batch schedule, reschedule, replies, messages, follows, over the web, the API and MCP), so the person hears it at once and nothing is stored as sent. `handlers.planRequired` turns the refusal into `402` with `code: "plan_required"` and one sentence, the same for every way of asking. A refused request does not use up its `Idempotency-Key`: the same request under the same key goes through after a plan starts, and counts once.
- `providerwrite` asks again right before each write, because a plan can end in between, and because a request the first check forgot must not get out. A post stopped there is held, not failed: `publisher/plan_hold.go` puts it back to `scheduled` with `held_at`.

`entitlements.RequirePlanToPublish` switches the rule on once at startup, in cloud mode only. `OPENPOST_APP_E2E_PLANS=true` applies it outside cloud mode for browser tests. Self-hosted instances never have it.

- An organization without a running plan works within `no_plan` of the catalogue (5 accounts, one member, one Workspace, 5 GB). `entitlements.SubscriptionService.WithoutPlan` applies it.
- `entitlements.RunningPlan` is the one rule for whether a plan runs. The refusal above, the limits, the accounts a plan covers and `StandingOf` all ask it, with the time of the question; no job changes a status when a time is over. A plan runs while it is `active` or `trialing`, and for `renewal_grace_days` of the catalogue (3) after the payment of a renewal failed. That grace counts from the first failure (`past_due_since`, which later failures leave alone), needs a payment of this very subscription in `billing_payments`, so the first payment after a trial has none, and ends at once when the customer cancels or is paid back.
- `canceled`, `paused` and `past_due` without grace count as no plan for sending. Limits of what is stored stay readable, and exporting and deleting always work.
- Posts whose time comes while no plan runs are held and never go out by surprise. After a plan runs again their author gives them new times: one by one, or all at once with `POST /publications/held/reschedule`, which places them in the next free times in the order they were planned.
- `billing.StandingOf` says where an organization stands: `none`, `trialing`, `active`, `past_due`, `ended` or `gift`. `GET /workspaces/{id}/allowance` reports it as `standing` together with the posts that wait or were missed.

In the web app `lib/plan/plan-gate.ts` sits in the API client. A `402 plan_required` opens the plan dialog, the request waits, and the very same request goes out again when the plan runs. Closing the dialog leaves a draft.

### The trial

- The payment provider runs the trial: the price a first checkout uses carries it (`founder:monthly:trial`). `billing.Service.Offer` decides whether an organization gets one. A trial is given once to an organization and to a mailbox (aliases of the same mailbox count as one), and is not offered while another organization that had one holds the same social account (`trials.go`). It is asked again, under a lock on the mailbox, in the transaction that starts the trial: a checkout opened earlier does not give a second one. Somebody with a new address who pays before connecting the account gets another trial; a payment method is hurdle enough. Only a hash of the mailbox is stored, and forgotten a year after the organization is gone.
- `do_not_bill` changes the plan within a trial; the trial keeps its end.
- `trial_extensions` is where the back office asks for more days. The worker moves the next bill at the provider and records the answer.

### Payments that start no plan

An organization has one plan. When a second one is paid for, the order of a checkout is paid twice, a trial was used since the checkout was opened, or the checkout was given up with its account, `applySubscription` refuses the subscription (`returns.go`). It is written to `billing_returns` (migration 9018), ended at the provider, and everything it charged goes back. The row is settled only when both are done. The worker tries again every minute at first and then less often; after five tries every administrator of the instance gets a mail. `GET /billing/checkout/{attempt_id}/return` answers `failed` with `refused` and `paid_back`, which the payment page puts into words.

To keep this rare, a checkout takes its old order back before it opens a new one, and a plan that starts takes back the organization's other open orders.

### Notices

The worker's `tendPlans` runs every minute (extensions, returns, notices) and every hour (subscriptions nothing was heard of, forgotten trials). `notifications.TellAboutPlan` writes by mail and in the app: three days before the first payment (the day, the amount, where to cancel), when the payment of a renewal failed (until when posts still go out), when nothing goes out for want of a payment, and when a plan ended. Each is sent once per subscription and period.

### Gifts

A subscription with provider `admin` is a plan nobody pays for: our own Workspaces and the accounts platforms review us with. `openpost gift-plan` gives, lists and takes back; `PUT /admin/users/{user_id}/plan` does the same from the Users page. A gift is refused while a payment provider collects for the organization (`ErrPaysForPlan`). Migration 9016 lists every organization that existed before plans; `billing.GiveDuePlans` gives each of them a plan at startup, before the rule above is switched on.

### Accounts beyond the plan

A team can end up with more connected accounts than its plan includes: a plan ended, or a smaller one was chosen. Nothing is disconnected or deleted.

- `entitlements.PausedAccounts` decides which accounts the plan covers: the organization's active accounts in the order they were connected, up to the limit. The rest are paused. Removing an account or raising the limit covers the next one again; there is no stored paused state.
- Queuing a post to a paused account answers `402` with `Paused accounts: <names>` (`requireCoveredAccounts`). The publisher makes the same check before anything is sent (`requireCoveredAccount`), so a post that was scheduled earlier fails with the `billing_required` kind and `deliveryfailure.AccountPausedMessage`, and its other destinations go out.
- `GET /accounts` marks each paused account with `paused_by_plan` and `paused_reason`. The account page shows a **Paused** badge and says how many are paused in the limit notice.
- X is left out without a plan (`platform_x: 0`), because X charges for every post. A plan's `x_posts_monthly` counts posts without a link; posts with a link are refused. None of it is shown until `show_x` in the catalogue is `true`.

### Starter tasks and the weekly goal

`services/startertasks` is the start of an organization: seven tasks in a fixed order (first draft, first account, first post, weekly goal, a post translated into another language, second platform, three posts within seven days). Home shows them as one card. An instance without AI configured cannot translate, so it leaves that task out and has six. An organization that says a team uses it has one more, "invite a colleague".

- Nothing records that a task is done. `startertasks.Load` reads completion from the organization's posts, accounts, weekly goal and translation count (`post_translations_monthly` in `usage_counters`), across all of its Workspaces.
- `GET /api/v1/workspaces/{id}/starter-tasks` is a pure read. The tasks are a guide: every one is open at once, and none changes a limit.
- After signing up, a Workspace admin can say what the organization mostly posts and whether one person or a team uses it (`starter_profiles`, migration 9005; `PUT /api/v1/workspaces/{id}/starter-profile`). Both answers are optional, and saving empty answers records that the questions were skipped. Home asks before the first post is out. The kind of content decides the platforms a first post is marked for before any account is connected.
- A Workspace admin skips a task or puts it back with `PUT /api/v1/workspaces/{id}/starter-tasks/{task_key}/skip` (`starter_task_skips`, migration 9004).

### Where the limits are shown

`GET /api/v1/workspaces/{id}/allowance` lists accounts, members, AI actions and media storage with their usage, and the plan's standing. **Settings → Plan and usage** (`PlanSettingsTab.svelte`) shows the plan, what happens next and when, the usage, the way to another plan, the payment method and invoices, and how to cancel. `plan-notice.svelte` shows across every page while a payment failed, while posts wait for a plan, and after posts were missed. The sidebar names the end of a trial or of a canceled plan. Plan limits are decimal, so storage is formatted with the `si` base. All of it is hosted-only.

The hourly reminder sweep (`notifications.RunPlanNudgeSweep`) sends `week_unplanned` once a week, in the app only, on the third morning of a week with nothing planned, to Workspaces that published in the last 28 days. `workspace_nudges` (migration 9006) holds one row per Workspace, kind and period, written before the notification, so a reminder is never repeated after its job rows are pruned.

### Published video files

Published videos are kept for as long as the organization exists. A file added on the publish page is `temporary` until its post is published; then `medialifecycle.KeepForPublication` makes it a library file. Copies made for one platform (`image_fit`, `image_optimization`, `text_card`) stay `temporary` and out of the library, and live as long as their post.

### AI actions and translation

Without a plan an organization has `ai_actions_monthly` AI actions a month (20 in the plan catalogue). `PostBuilderHandler.admitAIAction` checks it before a model call and answers 402 when the month is used up; `countAIAction` counts a call that gave the author something: a built post, a suggestion, a shortened text that changed, a translation. A plan that leaves the limit out is not counted against. The plans do not define it.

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
- `x_posts_monthly`
- `social_accounts`
- `workspaces`
- `team_members`

## Next enforcement points

- Approval workflows, shared calendars, or other future team-only features should use the same entitlement service instead of checking plan IDs directly.

## Paddle configuration

Hosted/cloud deployments need the complete set below. Set it in the backend process environment or through **Settings → Instance → Configuration → Billing** - this is the single runtime location. In local devenv, use `apps/server/.env`; in Docker/production, use the backend container environment. Bare `PADDLE_*` without the `OPENPOST_` prefix is never consumed and triggers a startup warning that lists the ignored names without printing values. An instance administrator can intentionally override an existing environment value; the screen names the environment source and labels the override before and after saving. Database-backed secrets are encrypted and write-only, and every saved change requires a server restart. In cloud mode the backend validates all required Paddle variables at startup and fails with the exact missing `OPENPOST_PADDLE_*` names without printing secret values.

- `OPENPOST_PADDLE_API_KEY`
- `OPENPOST_PADDLE_ENVIRONMENT`
- `OPENPOST_PADDLE_CLIENT_TOKEN`
- `OPENPOST_PADDLE_WEBHOOK_SECRET`
- `OPENPOST_PADDLE_CHECKOUT_RETURN_URL` (optional)

Leave them all empty to run without payment: then no plan is on sale, and whoever has none can write but not send. A partly filled set is a startup error.

Prices have no setting. `scripts/postcc/paddle-catalog.mjs` creates them from the catalogue and names each in its custom data (`postcc_price`, such as `founder:annual:trial`). The server reads Paddle's active prices, compares amount, period, quantity and trial with the catalogue, keeps the answer for an hour, and does not sell a price that differs.

`OPENPOST_PADDLE_ENVIRONMENT` must be exactly `sandbox` or `production`. The API-key and client-token prefixes must match the selected environment, which prevents a sandbox browser from sending a checkout to the live catalog or the reverse.

`OPENPOST_PADDLE_CHECKOUT_RETURN_URL` is the OpenPost checkout completion URL. It normally points to `/checkout?status=success`. The web app does not wait for the webhook: `GET /billing/checkout/{attempt_id}/return` asks Paddle for the transaction and its subscription itself, so a plan runs seconds after the payment method is confirmed, and the webhook that follows changes nothing.

Checkout endpoints return `503` when Paddle is not configured or a price is missing or wrong there. User input errors, such as an unknown OpenPost plan ID, remain `400`.

## Billing data and portal boundary

The billing status API reads the local Paddle subscription and customer mirrors plus OpenPost usage counters. It returns the billing contact only when a Paddle customer snapshot contains an email. It does not synthesize missing plan, status, date, limit, contact, or amount facts. OpenPost has no dedicated payment-method, card, invoice, or receipt records. Raw provider payloads remain available for reconciliation and audit, but the product does not parse them into locally managed payment methods or invoice documents.

Portal requests accept `manage`, `update_payment_method`, `cancel_subscription`, `invoices`, or `billing_details`. Paddle currently returns purpose-specific subscription URLs for payment-method updates and cancellation. The service verifies that such a URL belongs to the local subscription. Invoices and billing details use Paddle's general portal because Paddle does not expose purpose-specific URLs for them. A missing exact link also falls back to the general URL. The response reports `used_generic_fallback`, and every request creates a new temporary session whose URL is not persisted.

The server opens each order (`POST /transactions` with the price, and the checkout's and organization's IDs as custom data); the browser only shows Paddle's form for that transaction, inline in the plan dialog, and can change neither the price nor the trial. `services/billing/provider.go` is the interface every payment provider implements (orders, subscriptions, changes, refunds, the customer's own page); `paddle_provider.go` and `paddle_events.go` are the only one so far. `billing_subscriptions.provider` says where a plan is paid: `paddle`, `admin` for a gift, and `app_store` and `google_play` for plans bought in the phone apps. What a plan allows never depends on it.

The phone stores are not payment providers of that interface: they take the money, renew, refund and change the plan themselves. `services/billing/stores.go` holds the interface they implement (`services/appstore`, `services/playstore`) and stores what they say as the same subscription. `POST /billing/store/intent` opens a purchase and gives the ID that the app hands to the store, `POST /billing/store/purchases` takes the store's proof, and the stores send their notifications to `/billing/app-store/notifications` and `/billing/google-play/notifications`. The server asks the store after every one of them and believes no phone. `store_purchases` says which organization a purchase belongs to. That changes only when the plan of that organization was over before the same store customer opened a purchase for another one, because Apple keeps one subscription ID for a customer. While that plan runs, `POST /billing/store/intent` refuses the customer before anything is paid (`pays_for_another_organization`): it knows them by their account here or by the Apple app transaction ID, which `store_purchases.store_customer` keeps from the signed transaction. A plan is given even when the store cannot say what was paid (`Unpriced`); the amounts follow with the next news or the daily question. A plan its store does not know ends three days after its period. A failed renewal is `past_due` there as well, from the moment the store names or, at Google, from the first news of it, so `RunningPlan` gives a store plan the same grace whatever the store itself allows.

`billing_payments` holds one row for each payment and refund, with the net amount, tax and fee of Paddle's payment event. `openpost refund-payment` pays one back. A full refund of the latest payment ends the plan.

An organization has one paid plan at a time. A second subscription, or a trial that was not offered, is refused and canceled at Paddle at once; the log names the payment to give back.

Webhooks may be duplicated or arrive out of order. The worker therefore retrieves the current Paddle customer, subscription, or completed transaction before writing local mirrors. Event `occurred_at` is retained for delivery audit, but it never overrides a newer canonical subscription snapshot. The subscription mirror applies only a strictly newer Paddle `updated_at` value; an identical snapshot is an idempotent no-op, and conflicting payloads with the same provider version fail closed.

## Failed-payment recovery

Paddle changes an automatically collected subscription to `past_due` after a failed payment and runs the recovery schedule configured for the Paddle account. OpenPost does not invent a payment deadline because retry timing and the final action can differ by account. It records when the current canonical `past_due` state began, restricts paid-plan actions immediately, and shows the issue to every affected organization member.

Organization owners and admins can start recovery in one action. OpenPost creates a new Paddle portal session for each click, requests links for the exact local subscription, and verifies that Paddle returned the same customer. It returns the exact temporary `update_subscription_payment_method` URL when Paddle provides one, or the new general portal URL as a safe fallback. The URL is never stored. Members without billing permission see the same account-wide state and are told to contact an organization owner or admin.

Paddle remains the source of truth after the payment method changes. The notice stays visible until a signed webhook job fetches a strictly newer canonical subscription with `active` status. That recovery clears `past_due_since` and restores paid-plan access. A stale or repeated `past_due` event cannot reinstate the failure after the newer active snapshot has been saved.

See Paddle's documentation for [`past_due` subscription recovery](https://developer.paddle.com/webhooks/subscriptions/subscription-past-due/), [webhook delivery and ordering](https://developer.paddle.com/webhooks/about/how-webhooks-work/), and [temporary payment-method portal links](https://developer.paddle.com/build/subscriptions/update-payment-details/).

Access is granted only for `active` and `trialing` subscriptions. A scheduled cancellation keeps access while Paddle still reports one of those states. `past_due`, paused, and canceled subscriptions do not grant paid-plan access. API handlers consume the local snapshot only.

See the [canonical Hosted service pricing](https://openpo.st/pricing) for current plan names, prices, trial terms, and limits.

## Hosted packages

The internal plan IDs are older than the names: `founder` is Starter, `team` is Pro, `agency` is Team. The legacy plan IDs `starter` and `pro` are no longer selectable. A limit the catalogue leaves out is unlimited.

An organization pays one subscription. The limits on what an organization holds at one time (connected accounts, members, stored media) are counted across all of its Workspaces: Pro has twenty accounts in all, wherever they are connected. `entitlements.PlanWorkspaces` names the Workspaces that count together, and `entitlements.AccountsInUse`, `workspaceteam.SeatsInUse` and `medialifecycle.StoredBytes` count over them. A mutation that takes a place holds `entitlements.LockPlanUsage` after its Workspace lock, so two Workspaces cannot both take the last one. Active members and outstanding invitations consume the member places, including the owner; a person in several Workspaces takes one place, and inviting someone who already has a place needs no free one. Of more accounts than the plan includes, the ones connected first in the organization stay in use and the later ones are paused. Monthly counts (posts, AI actions, uploaded bytes) stay with each Workspace. Plans set no monthly limit on posts. AI writing has no separate invoice or credit pack. There is no automated usage billing; the X publishing safety budget remains separate from subscription limits.

### Changing a paid plan (PostCC)

A paying organization changes plan or billing period on its existing subscription, from the plan page (`PlanChangeDialog.svelte`). `POST /billing/plan-change/preview` and `POST /billing/plan-change` take a Workspace or organization, a plan and a period, and need the standing a checkout needs. The service is `billing.PreviewPlanChange` and `billing.ChangePlan` (`services/billing/plan_change.go`).

- Paddle applies every change at once and has no "at the end of the period" for plan changes. Both calls send the subscription's one item replaced, with `proration_billing_mode: prorated_immediately` (`do_not_bill` in a trial): Paddle credits the unused time on the old price, charges the rest of the period on the new one (a whole new period when the billing interval changes), and collects the difference now or keeps it as credit toward later bills. Credit is not paid out.
- The amounts the customer sees before confirming are Paddle's own preview (`update_summary.result`, `recurring_transaction_details.totals.total`, `next_billed_at`), never a local calculation.
- The change is sent with `on_payment_failure: prevent_change`, so a declined card leaves the plan as it was.
- A refusal has a reason the page words: `no_subscription`, `same_plan`, `past_due`, `cancellation_scheduled`, `not_active`, `payment_declined`, `renewal_due` (Paddle refuses changes within 30 minutes of a bill). The preview answers 200 with `blocked`; the change answers 409 and names the reason in `errors[0].message`. Paddle's other failures answer 502 and stay in the log.
- A checkout binds a subscription to the plan that was paid for, and the first reconciliation still requires the checkout's exact price. Once bound, the plan in force is the one whose price Paddle bills (`planInForce`): that is how a change made here, and its later webhooks, reach `billing_subscriptions`. A price that is none of the plans' is refused. `ChangePlan` reconciles Paddle's answer itself, so the new limits hold before the webhook arrives.
- The preview lists what the organization holds beyond the new plan (`over`), counted across its Workspaces as the limits are. Accounts beyond the limit are paused, the ones connected last. Members, Workspaces and stored media stay as they are and none can be added until the organization is within the limit: after a downgrade an organization can therefore keep more members and Workspaces than its plan sells. That gap is open.
- `billing/status` reports `billing_period`, derived from the subscription's price.

### Canceling (PostCC)

`POST /billing/cancel` ends the plan with its period, or at once with `at_once`; a plan with a failed payment always ends at once. `POST /billing/keep` takes a scheduled cancellation back. Both are on the plan page; Paddle's own pages are only needed for the payment method, invoices and billing details.

To walk every flow locally without a Paddle account, use `scripts/postcc/paddle-standin.ts`; `tests/plans` does so in a browser.
