---
title: API tokens
nav: API tokens
description: Create a PostCC API token, choose its access level, limit it to one Workspace, set its expiry and remove it.
---

# API tokens

A token lets a program act as you. Give each program its own token, with the least access it needs.

## Create a token {#create}

1. Open **Settings**, then **Developer access**. If **Developer access** is not in the settings menu, open **AI assistant** and choose **Developer access** at the bottom of that page.
2. Fill in **New token name**. Use the name of the program, so you know later which one to remove.
3. Choose the **Access level**, the **Workspace access** and the **Expiration**.
4. Choose **Create token** and copy it. It starts with `pcc_` and is shown once. If you lose it, remove it and create another.

## Access levels {#levels}

| Access level                 | What the token can do                                                                                                         |
| ---------------------------- | ----------------------------------------------------------------------------------------------------------------------------- |
| **REST API read-only**       | Read Workspaces, accounts, media, schedules, posts and results                                                                |
| **REST API read and change** | Everything above, and create, edit, schedule, publish and retry posts, upload media, and manage webhooks                      |
| **MCP read-only**            | For an AI assistant that connects with a token: look, change nothing                                                          |
| **MCP read and change**      | For an AI assistant that connects with a token: create, schedule, publish and reply                                           |
| **Full access**              | Everything you can do in PostCC yourself, including what the levels above leave out. Give it only to a script you fully trust |

A token never has more access than you do. If you are an editor of a Workspace, your token cannot do what only its admins can, such as managing webhooks.

Most AI assistants do not need a token: they [sign in through the browser](/mcp/).

## Limit a token to one Workspace {#workspace}

Under **Workspace access**, **Current workspace** limits the token to the Workspace you are in. **All workspaces** lets it reach every Workspace you can. Prefer one Workspace.

## Expiry {#expiry}

A token expires after 90 days unless you choose otherwise: 30 days, 90 days, 1 year, **Custom date**, or **Never**.

> **A token that never expires is a standing key.** Anyone who gets it keeps access until you remove it. Prefer a date, limit the token to one Workspace, and keep it in a secret store.

## Send the token {#send}

Send it in the `Authorization` header of every request:

```sh
curl {{API}}/workspaces \
  -H "Authorization: Bearer $POSTCC_TOKEN"
```

| Answer | Meaning                                                                                                                                             |
| ------ | --------------------------------------------------------------------------------------------------------------------------------------------------- |
| `401`  | The token is missing, mistyped, expired or removed                                                                                                  |
| `403`  | The token is valid but may not do this: its access level is read-only, it is limited to another Workspace, or your role in the Workspace is too low |

## Remove a token {#remove}

Open **Settings**, **Developer access**, find the token and choose **Remove access**. It stops working at once. The list shows when each token was last used, which helps to find the ones nothing uses any more.

## Keep tokens safe {#safe}

- Keep tokens in your platform's secret store or in environment variables, not in source code, chat messages or screenshots.
- Give each program its own token. When one leaks, you remove one.
- Remove a token when its program stops running.
- If a token may have leaked, remove it first and look for the cause after.
