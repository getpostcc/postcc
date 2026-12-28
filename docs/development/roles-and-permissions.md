---
description: The capability matrix for organization and workspace roles, and where each capability is enforced.
---

# Roles and Permissions

An agency owns one Organization with a Workspace per client brand. Agency staff hold organization roles (owner, admin, member) and workspace roles (admin, editor). The agency's clients hold the approver role in their own workspace. Viewers only read.

Organization roles do not open a workspace on their own. Every workspace action goes through `workspaceaccess.Authorize`, which requires an active workspace membership. Organization owners and admins become workspace admins of the workspaces they create, and an owner can add themselves to any workspace. The organization role adds the organization-wide capabilities in the matrix.

## Workspace levels

`apps/server/internal/services/workspaceaccess/access.go` turns a role into levels in one place, `roleMeetsLevel`:

| Level                       | admin | editor | approver | review-only approver   | viewer |
| --------------------------- | ----- | ------ | -------- | ---------------------- | ------ |
| `LevelRead`                 | yes   | yes    | yes      | no                     | yes    |
| `LevelReview` (scoped read) | yes   | yes    | yes      | yes, review scope only | yes    |
| `LevelConnect`              | yes   | yes    | yes      | no                     | no     |
| `LevelApprove`              | yes   | no     | yes      | yes                    | no     |
| `LevelEdit`                 | yes   | yes    | no       | no                     | no     |
| `LevelAdminister`           | yes   | no     | no       | no                     | no     |

A review-only approver is an approver in a workspace with `approver_review_only` set. See [Client reviews and series](client-reviews-and-series.md#review-only-approver-access).

## Capability matrix

"Org owner" and "Org admin" assume the person is also a workspace admin of the workspace, which is how they normally reach it.

| Capability                                                         | Org owner | Org admin | WS admin  | Editor    | Approver         | Approver, review-only | Viewer    | Enforced by                                                                                             |
| ------------------------------------------------------------------ | --------- | --------- | --------- | --------- | ---------------- | --------------------- | --------- | ------------------------------------------------------------------------------------------------------- |
| Read posts, calendar, analytics                                    | yes       | yes       | yes       | yes       | yes              | review scope only     | yes       | `LevelRead` / `LevelReview`                                                                             |
| Create, edit, schedule, publish posts                              | yes       | yes       | yes       | yes       | no               | no                    | no        | `LevelEdit`                                                                                             |
| Submit a post for client review                                    | yes       | yes       | yes       | yes       | no               | no                    | no        | `LevelEdit`                                                                                             |
| Approve or request changes                                         | yes       | yes       | yes       | no        | assigned reviews | assigned reviews      | no        | `LevelApprove` plus reviewer assignment                                                                 |
| Connect or reconnect social accounts                               | yes       | yes       | yes       | yes       | yes              | no                    | no        | `LevelConnect`                                                                                          |
| Disconnect an account or revoke its grant                          | yes       | yes       | yes       | yes       | no               | no                    | no        | `LevelEdit` (`getEditableAccount`)                                                                      |
| Upload or delete media                                             | yes       | yes       | yes       | yes       | no               | no                    | no        | `LevelEdit`                                                                                             |
| Workspace general settings (name, timezone, color, client review)  | yes       | yes       | yes       | no        | no               | no                    | no        | `LevelAdminister`, `PATCH /workspaces/{id}/settings`                                                    |
| Posting schedule                                                   | yes       | yes       | yes       | no        | no               | no                    | no        | `LevelAdminister`, `/posting-schedules` writes                                                          |
| Brand kit (Brand tab)                                              | yes       | yes       | yes       | yes       | no               | no                    | no        | `LevelEdit`, `PUT /image-editor/brand-kit`                                                              |
| Choose the workspace theme                                         | yes       | yes       | yes       | no        | no               | no                    | no        | `LevelAdminister`, `PUT /theme-assignments/{workspace_id}`, refused while the organization locks themes |
| Organization themes (create, edit, publish, delete, default, lock) | yes       | yes       | no        | no        | no               | no                    | no        | organization owner or admin (`themes/repository.go`)                                                    |
| App branding, organization default and override policy             | yes       | yes       | no        | no        | no               | no                    | no        | organization owner or admin (`appbranding.organizationAdmin`)                                           |
| App branding, workspace override (name, logo)                      | yes       | yes       | yes       | no        | no               | no                    | no        | `LevelAdminister`, only when the organization allows overrides                                          |
| Invite or remove members, change roles                             | yes       | yes       | yes       | no        | no               | no                    | no        | `LevelAdminister`, `/workspaces/{id}/invitations` and `/members/{user_id}`                              |
| Delete the workspace                                               | yes       | no        | no        | no        | no               | no                    | no        | organization owner, recent authentication, name confirmation                                            |
| Billing and plan                                                   | yes       | yes       | no        | no        | no               | no                    | no        | organization owner or admin                                                                             |
| API tokens and developer access                                    | own token | own token | own token | own token | own token        | own token             | own token | A token acts as its owner's membership and never exceeds it                                             |
| Automations and workflows: create or edit                          | yes       | yes       | yes       | yes       | no               | no                    | no        | `LevelEdit` (`workflows.Service.Save`)                                                                  |
| Automations and workflows: publish                                 | yes       | yes       | yes       | no        | no               | no                    | no        | `LevelAdminister` (`workflows.Service.Publish`)                                                         |
| Inbox replies and engagement actions                               | yes       | yes       | yes       | yes       | no               | no                    | no        | `LevelEdit` (`engagement`, `messaging`)                                                                 |

An external application installation acts at `LevelAdminister` in the workspaces it was granted, which only an admin can grant.

## What a client is for

The client owns the brand. They connect the brand's accounts, read what the agency plans, and approve or send back what the agency asks them to review. They do not author content, disconnect accounts the agency publishes with, or change how the workspace is set up: name, timezone, theme, branding, posting schedule, brand kit and members stay with the agency. A viewer only reads.

## Tests

- `apps/server/internal/services/workspaceaccess/role_matrix_test.go` pins the level table.
- `apps/server/internal/api/workspace_role_settings_test.go` calls every settings-type endpoint through the router as each role, including a review-only approver, and expects 403 or 404 below the required level.
- `apps/server/internal/api/review_only_sweep_test.go` calls every operation as a review-only approver.

## Web

Settings hides nothing an admin can use. For other roles, the General, Brand, Schedule and Members tabs render read-only with one line naming who can change them, and the Appearance tab shows the theme choice only to admins. The invite and role controls in Members describe each role in one line, from this matrix.

## Disabled accounts

An operator turns an account off by setting `users.disabled_at` together with `users.disabled_reason`, and on again by clearing both. The operator's console writes the columns; the app has no screen for it. Nothing is deleted either way.

The terms let us act without notice for four reasons only: `abuse`, `security`, `legal` and `payment_fraud`. The database takes no other and no account without one. For anything else a person writes to the customer first.

- **Sign-in.** A disabled person cannot sign in, in any way: `sessions.CreateSession` refuses under a lock on the user row, and the answer is `409 account_disabled`. A database trigger ends all their sessions, browser and phone, the moment the column is set, so no refresh works either. After enabling they sign in again.
- **Keys.** API keys, MCP sign-ins and connected apps of a disabled person are refused while the account is off and work again afterwards (`apitokens`).
- **Posts.** `entitlements.MayPublish` refuses a workspace when every owner of its organization is disabled (`services/disabledaccounts`). What is due then is held like a post without a plan: `publications.held_at` is set, nothing is sent and nothing fails. Sending now, replies, messages and reposts are refused. After enabling, held posts wait for a new time; posts whose time is still ahead go out as planned.
  A post that has begun stops too: `entitlements.MayFinish` is asked before each further part.
- **Plan and letter.** `billing.FollowDisabledAccounts` looks once a minute. A Paddle plan whose owners are all disabled is canceled for the end of the period (now, when a bill is unpaid) and kept again when one of them is back before that; nothing is paid back. What Paddle did not do yet is in `disabled_account_plans.last_error`, with the next try in `retry_at`; clearing `retry_at` asks for a try within a minute. The person gets one letter for each time, naming the reason (`notifications/account_letter.json`).
- **Teams.** Disabling a member stops only that person. The team goes on as long as one owner's account is on.
