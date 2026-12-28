---
title: API reference
nav: API reference
description: The PostCC HTTP API's base address, request rules, errors, paging and every endpoint, with the OpenAPI contract to download.
---

# API reference

The rules every request follows, and the list of endpoints.

## Base address {#base}

```text
{{API}}
```

Every request is HTTPS, sends `Authorization: Bearer <token>`, and sends and receives JSON. Times are RFC 3339 in UTC, such as `2027-01-05T09:00:00Z`.

## The contract {#contract}

[`openapi.json`](/openapi.json) is the OpenAPI 3.1 description of the endpoints on this page: every field of every request and answer. Load it in an API client such as Postman, or generate a client for your language from it.

## Requests that change something {#writes}

- **`Idempotency-Key`.** Send a key of your own with every request the list marks for it. The same request sent again with the same key returns the first answer. The same key with a different body answers `409`.
- **`expected_revision`.** A post has a `revision` that grows with every change. Send the one you last saw when you change, schedule, publish or cancel a post. If the post changed since, the answer is `409` and nothing is overwritten.

## Paging {#paging}

A list returns one page. When there is more, the answer has the header `X-Has-More: true`, and `X-Next-Cursor` holds the value to send as the `cursor` parameter for the next page. Send `limit` to choose the page size.

## Errors {#errors}

An error answer is a JSON object with `status`, `title`, `detail` and a stable `code`:

```json
{
  "title": "Not Found",
  "status": 404,
  "detail": "publication not found",
  "code": "not_found"
}
```

Have your code branch on `code`, not on the wording of `detail`.

| Status       | What to do                                                                                                                            |
| ------------ | ------------------------------------------------------------------------------------------------------------------------------------- |
| `400`, `422` | Fix the request. `detail` says what is wrong                                                                                          |
| `401`        | The token is missing, wrong, expired or removed. Use a valid one                                                                      |
| `402`        | No plan is running (`code` is `plan_required`), a limit of your plan is reached, or an account is paused. `detail` says which         |
| `403`        | The token may not do this. Check its access level, its Workspace and your role                                                        |
| `404`        | Check the address and the id. A token limited to one Workspace cannot see another's posts                                             |
| `409`        | The post changed, or an `Idempotency-Key` was reused with a different body. Read the post again                                       |
| `429`        | Too many requests of this kind. Wait, for the number of seconds in the `Retry-After` header when there is one                         |
| `5xx`        | Something went wrong on our side. Read again freely. Before repeating a write, send the same `Idempotency-Key` or read what was saved |

Every answer has an `X-Request-Id` header. Include it when you write to [{{EMAIL}}](mailto:{{EMAIL}}) about a request.

## Limits {#limits}

Publishing, scheduling and replying need a plan, over the API as in the app. Without one the answer is `402` with the code `plan_required`, and nothing is sent. Send the same request again once a plan is running; the `Idempotency-Key` of a refused request is still free. The plan's limits, such as connected accounts and media storage, apply as well, and `detail` says which one is reached. A post that was scheduled earlier waits when its time comes and no plan is running: it is neither sent nor lost, and you give it a new time.

## Endpoints {#endpoints}

Each endpoint lists the access level its token needs. Paths are relative to the base address. The API calls a post a publication and its version for one account a rendition.

{{ENDPOINTS}}
