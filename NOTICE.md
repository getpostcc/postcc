# PostCC notice

PostCC is a modified version of [OpenPost](https://github.com/getopenpost/openpost).

- Upstream project: OpenPost, © its authors and contributors, licensed under **AGPL-3.0-only**.
- PostCC keeps the upstream `LICENSE`, the third-party notices in `licenses/`, and every upstream copyright notice unchanged.
- PostCC's changes are licensed under the same terms, AGPL-3.0-only.
- The PostCC name and logo are not licensed with the code (AGPL-3.0 section 7(e)). PostCC 的名称和图标不随代码授权。
- Modifications began on 2026-12-16, on top of upstream commit `cb537bd5` (v9.16.0 line). The published source carries no history; its `MODIFIED-FILES.md` lists every file added, modified or removed since that commit.

## What differs from upstream

| Area                    | Change                                                                                                                                                                                                     | Where                                                                       |
| ----------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------- |
| Product name and look   | The app shows "PostCC" and its own mark and default theme where no organization branding applies. Technical identifiers (`OPENPOST_*` variables, Go module path, package names) keep their upstream names. | `apps/server/internal/productbrand`, `packages/ui`, `assets/brand/postcc`   |
| Publishing screens      | A shorter navigation, one publish page with a part per account, a guided home page, and Chinese and other translations of what is new.                                                                     | `apps/web`                                                                  |
| Collections             | Group a workspace's media and posts under one name, such as a product, a client or a campaign.                                                                                                             | `apps/server/internal/services/collections`, `apps/web/src/lib/collections` |
| Localized copy          | A destination can carry its title, description and link in more than one language. YouTube receives them as native localizations.                                                                          | `apps/server/internal/localizedcopy`, `apps/web/src/lib/localized-copy.ts`  |
| Accounts and plans      | Hosted sign-up with email checks, paid plans that start with a free trial and are collected through Paddle, and account deletion.                                                                          | `apps/server/internal/services`, `packages/plan-catalog`                    |
| Assistants              | A short MCP tool list for publishing through an AI assistant.                                                                                                                                              | `apps/server/internal/api/handlers/mcp_postcc_*.go`                         |
| Schema                  | Fork migrations use versions 9001 and up, so they never collide with upstream files.                                                                                                                       | `apps/server/internal/database/schema/9*.sql`                               |
| Developer documentation | The pages for the HTTP API, webhooks and MCP.                                                                                                                                                              | `apps/developer-docs`                                                       |
| Source link             | The app links to the source code of the running version when `OPENPOST_SOURCE_URL` is set.                                                                                                                 | `apps/server/internal/config`, `apps/web`                                   |

## Code from PostMovo

[PostMovo](https://github.com/crazyniu/postmovo) is another modified version of OpenPost, © its authors, licensed under **AGPL-3.0-only**. These parts of PostCC are ported from it or follow its design. Its name, texts and pictures are not used.

| Area                                                                                                                                                                                                                                  | From                                          | Where                                                                                                      |
| ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | --------------------------------------------- | ---------------------------------------------------------------------------------------------------------- |
| A YouTube video counts as published when only its cover, captions or playlist were not taken, and those can be added later                                                                                                            | commits `b9929b5` (#587) and `b971a19` (#592) | `apps/server/internal/platform/extras.go`, `apps/server/internal/services/publisher/missing_extras.go`     |
| A planned post whose account needs reconnecting waits up to seven days and goes out by itself once the account works                                                                                                                  | commits `c06545d` (#615) and `d37c14f` (#623) | `apps/server/internal/services/reconnectwait`, `apps/server/internal/services/publisher/reconnect_wait.go` |
| Before Instagram reports a failure it looks whether the post is out                                                                                                                                                                   | commit `df63f59` (#563)                       | `apps/server/internal/platform/instagram_sent_post.go`                                                     |
| A new account records once where the person came from                                                                                                                                                                                 | commit `df63f59` (#563)                       | `apps/server/internal/services/signups`, `apps/web/src/lib/sign-up-origin.ts`                              |
| Turning an account off keeps it out and stops its workspaces from sending, without deleting anything                                                                                                                                  | commit `df63f59` (#563)                       | `apps/server/internal/services/disabledaccounts`                                                           |
| Selling plans: finding Paddle prices by a key in their custom data, starting the plan from the paid transaction before the webhook arrives, changing a plan during a trial without a charge, and taking back a scheduled cancellation | commit `52ab6e1`                              | `apps/server/internal/services/billing`, `scripts/postcc/paddle-catalog.mjs`                               |

## Code taken from another version

Pushes to the phone app follow [PostMovo](https://github.com/crazyniu/postmovo), another modified version of OpenPost under AGPL-3.0-only: a phone belongs to the session it signed in with, one queued job per phone, and the Firebase sender (`apps/server/internal/services/fcm`, `apps/server/internal/services/notifications/push.go`). Its name, texts and pictures are not used.

## AGPL obligations

AGPL-3.0 section 13 applies to anyone who lets users interact with a modified version over a network: those users must be offered the Corresponding Source of the version they use. Anyone who runs a further modified version of PostCC takes on the same obligation and should point `OPENPOST_SOURCE_URL` at their own source.
