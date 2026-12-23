---
title: Create and publish posts
nav: Posts
description: Create a draft over the PostCC API, schedule it or publish it now, read each account's result, and retry safely.
---

# Create and publish posts

A post starts as a draft. You check it, then publish it now or schedule it, and read the result for each account.

You need a token with **REST API read and change** access, your `workspace_id` and the `id` of each account, as in the [quickstart](/quickstart/).

## How a post is built {#model}

The API calls a post a **publication** and its version for one account a **rendition**. The publication holds the text, the media, the schedule and the overall status. Each rendition belongs to one connected account and has its own status and, once published, its own link.

| Status       | Meaning                                                |
| ------------ | ------------------------------------------------------ |
| `draft`      | Saved, not on the schedule                             |
| `scheduled`  | Waiting for its time                                   |
| `publishing` | Being sent to the platform                             |
| `published`  | Live. A rendition has its link in `external_url`       |
| `failed`     | Not published. A rendition says why in `error_message` |

## Create a draft {#create}

```sh
curl {{API}}/publications \
  -X POST \
  -H "Authorization: Bearer $POSTCC_TOKEN" \
  -H "Content-Type: application/json" \
  -H "Idempotency-Key: launch-day-draft" \
  --data '{
    "workspace_id": "'"$WORKSPACE_ID"'",
    "title": "Launch day",
    "content_profile": "short_text",
    "source_text": "The new import flow is live.",
    "social_account_ids": ["ACCOUNT_ID_1", "ACCOUNT_ID_2"]
  }'
```

| Field                |                                                                                                                                    |
| -------------------- | ---------------------------------------------------------------------------------------------------------------------------------- |
| `workspace_id`       | Required. The Workspace the post belongs to                                                                                        |
| `title`              | Required. A name for the post in your lists. Platforms that have titles, such as YouTube, take theirs from each rendition          |
| `content_profile`    | Required. The kind of post: `short_text`, `image_post`, `carousel`, `short_video`, `long_video`, `thread`, `story` or `link_share` |
| `source_text`        | Required. The text every account starts from                                                                                       |
| `social_account_ids` | The accounts to post to. PostCC creates one rendition for each. Leave it out for a draft without accounts                          |
| `media`              | Images or video, as `[{"media_id": "...", "alt_text": "..."}]`. See [Upload media](/media/)                                        |
| `scheduled_at`       | The time to publish, in RFC 3339 form such as `2027-01-05T09:00:00Z`                                                               |

The answer is the saved post with its `id`, its `revision` and its renditions.

## Change a post {#update}

Send the fields that change and the `revision` you last saw as `expected_revision`:

```sh
curl {{API}}/publications/PUBLICATION_ID \
  -X PUT \
  -H "Authorization: Bearer $POSTCC_TOKEN" \
  -H "Content-Type: application/json" \
  -H "Idempotency-Key: launch-day-edit-1" \
  --data '{"expected_revision": 1, "source_text": "The new import flow is live today."}'
```

If someone changed the post after that revision, the answer is `409` and nothing is overwritten. Read the post again, apply your change to what is there now, and send it with the new revision.

To give one account its own text, title or settings, replace its rendition with `PUT /publications/{id}/renditions`. The [contract](/openapi.json) lists every field.

## Check before publishing {#validate}

```sh
curl {{API}}/publications/PUBLICATION_ID/validate \
  -X POST \
  -H "Authorization: Bearer $POSTCC_TOKEN" \
  -H "Content-Type: application/json" \
  --data '{}'
```

```json
{
  "valid": false,
  "issues": [
    {
      "severity": "error",
      "code": "text_too_long",
      "message": "Text is over the 300 character limit",
      "provider": "bluesky",
      "field": "body",
      "scope": "destination",
      "scope_id": "34a57974-9b08-4ab6-afc7-083071941cce"
    }
  ]
}
```

An issue with `severity` `error` blocks publishing. `scope_id` is the rendition it is about. Scheduling and publishing run the same check and refuse a post that fails it.

## Publish now {#publish}

```sh
curl {{API}}/publications/PUBLICATION_ID/publish-now \
  -X POST \
  -H "Authorization: Bearer $POSTCC_TOKEN" \
  -H "Content-Type: application/json" \
  -H "Idempotency-Key: launch-day-publish" \
  --data '{"expected_revision": 2}'
```

The answer has a `job_id` and the new `revision`. A `200` means PostCC accepted the work, not that every platform has published it: [read the result](#result).

## Schedule for later {#schedule}

Set `scheduled_at` when you create or change the post, then put it on the schedule:

```sh
curl {{API}}/publications/PUBLICATION_ID \
  -X PUT \
  -H "Authorization: Bearer $POSTCC_TOKEN" \
  -H "Content-Type: application/json" \
  -H "Idempotency-Key: launch-day-time" \
  --data '{"expected_revision": 2, "scheduled_at": "2027-01-05T09:00:00Z"}'

curl {{API}}/publications/PUBLICATION_ID/schedule \
  -X POST \
  -H "Authorization: Bearer $POSTCC_TOKEN" \
  -H "Content-Type: application/json" \
  -H "Idempotency-Key: launch-day-schedule" \
  --data '{"expected_revision": 3}'
```

The time must be in the future. The job this starts stays `pending` until that time, so do not wait for it: use a [webhook](/webhooks/) or read the post later.

To take a post off the schedule, send its latest revision as `expected_revision` to `POST /publications/{id}/cancel`. The post goes back to `draft` and its time is cleared.

`GET /posting-schedules/next-slot?workspace_id=...` returns the next free time of the Workspace's posting schedule, if you would rather not pick a time yourself.

## Read the result {#result}

```sh
curl {{API}}/publications/PUBLICATION_ID \
  -H "Authorization: Bearer $POSTCC_TOKEN"
```

Look at each rendition:

| Field                      |                                                                    |
| -------------------------- | ------------------------------------------------------------------ |
| `status`                   | `published`, `failed`, or still `scheduled` or `publishing`        |
| `external_url`             | The link to the published post                                     |
| `error_message`            | Why it failed, in words                                            |
| `error_kind`, `error_code` | The same, for your code to branch on                               |
| `error_retryable`          | `true` when trying again can help, such as after a platform outage |

One account can fail while the others publish. `POST /publications/{id}/retry-failed` tries the failed accounts again without touching the published ones.

`GET /publications/{id}/events` lists what happened to the post, in order.

## List posts {#list}

```sh
curl "{{API}}/publications?workspace_id=$WORKSPACE_ID&activity_bucket=scheduled&limit=20" \
  -H "Authorization: Bearer $POSTCC_TOKEN" -i
```

`activity_bucket` is `all`, `scheduled`, `published`, `failed` or `draft`. When there are more posts, the `X-Has-More` header is `true` and `X-Next-Cursor` holds the value to send as `cursor` for the next page.

## Retry safely {#retries}

- **Send an `Idempotency-Key` with every write.** Use one key per thing you mean to do, such as `launch-day-publish`. Sending the same request again with the same key returns the first answer. The same key with a different body is refused with `409`.
- **After a timeout or a `5xx`, do not guess.** Send the same request with the same key, or read the post first to see what was saved.
- **Send `expected_revision` with every change.** It stops your program from overwriting an edit someone made in the app.
