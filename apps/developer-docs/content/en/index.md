---
title: PostCC for developers
nav: Overview
description: Use the PostCC HTTP API, webhooks and MCP server to publish and schedule posts from your own code or from an AI assistant.
---

# PostCC for developers

Publish, schedule and follow posts from your own code, or let an AI assistant do it for you.

## What you can do {#what}

- **Publish from your own system.** Create a post, attach media, pick the accounts, and publish now or at a time you choose, all over HTTP.
- **Hear what happened.** A webhook tells your server when a post is published, fails, is scheduled or is cancelled.
- **Work through an AI assistant.** Claude, ChatGPT, Cursor and other assistants connect to PostCC and write, schedule and check posts when you ask.

## Three ways in {#ways}

|                          | Use it for                                 | You sign in with                                      |
| ------------------------ | ------------------------------------------ | ----------------------------------------------------- |
| [HTTP API](/quickstart/) | Scripts, backends, scheduled jobs          | An API token                                          |
| [Webhooks](/webhooks/)   | Reacting when a post is published or fails | A signing secret that proves a request is from PostCC |
| [MCP](/mcp/)             | AI assistants that work in your Workspace  | Your PostCC account, in the browser                   |

## Addresses {#addresses}

|                            | Address                                  |
| -------------------------- | ---------------------------------------- |
| HTTP API                   | `{{API}}`                                |
| MCP                        | `{{MCP}}`                                |
| API contract (OpenAPI 3.1) | [`{{DOCS}}/openapi.json`](/openapi.json) |

## Words the API uses {#words}

- **Workspace.** Where your posts, media and connected accounts live. Most requests name one with `workspace_id`.
- **Account.** A social account connected to a Workspace, such as a YouTube channel.
- **Publication.** A post. The app says "post"; the API says `publication`. It holds the text, the media, the schedule and the status.
- **Rendition.** The version of a post for one account. A post sent to three accounts has three renditions, each with its own status and link.
- **Job.** Work PostCC does in the background, such as publishing. A request that starts one returns a `job_id` you can follow.

## Start here {#start}

1. [Quickstart](/quickstart/): create a token and publish your first post.
2. [API tokens](/tokens/): access levels, expiry and keeping tokens safe.
3. [Create and publish posts](/posts/): drafts, schedules, results and safe retries.
4. [Upload media](/media/): images and video for a post.
5. [Webhooks](/webhooks/): events, payloads and checking the signature.
6. [AI assistants (MCP)](/mcp/): connect Claude, ChatGPT, Cursor and others.
7. [API reference](/reference/): every endpoint, errors and limits.

Questions go to [{{EMAIL}}](mailto:{{EMAIL}}).
