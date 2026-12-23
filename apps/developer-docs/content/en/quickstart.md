---
title: Quickstart
nav: Quickstart
description: Create a PostCC API token, find your Workspace and accounts, and publish your first post with curl.
---

# Quickstart

Create a token, find your Workspace and accounts, then create and publish a post. About ten minutes.

You need a PostCC account with at least one connected account, and `curl`.

## 1. Create a token {#token}

1. Open **Settings**, then **Developer access**. If **Developer access** is not in the settings menu, open **AI assistant** and choose **Developer access** at the bottom of that page.
2. Under **New token name**, name the token after what will use it.
3. Under **Access level**, choose **REST API read and change**.
4. Choose **Create token** and copy it. It is shown once.

Keep the token in an environment variable, not in your code:

```sh
export POSTCC_TOKEN="paste the token here"
```

## 2. Find your Workspace {#workspace}

```sh
curl {{API}}/workspaces \
  -H "Authorization: Bearer $POSTCC_TOKEN"
```

```json
[
  {
    "id": "559e2845-f63d-41e0-8c56-acc4e61b5872",
    "name": "Seaside Studio",
    "role": "admin"
  }
]
```

The answer has more fields than shown here. Keep the `id`:

```sh
export WORKSPACE_ID="559e2845-f63d-41e0-8c56-acc4e61b5872"
```

## 3. List the connected accounts {#accounts}

```sh
curl "{{API}}/accounts?workspace_id=$WORKSPACE_ID" \
  -H "Authorization: Bearer $POSTCC_TOKEN"
```

```json
[
  {
    "id": "0b6f1c5e-7a51-4c0e-9d0a-3f1f6f0f8a11",
    "platform": "bluesky",
    "account_username": "seaside.bsky.social",
    "is_active": true
  }
]
```

Each `id` is what you put in `social_account_ids` to post to that account.

## 4. Create the post {#create}

Creating a post saves a draft. Nothing is published yet.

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
    "social_account_ids": ["0b6f1c5e-7a51-4c0e-9d0a-3f1f6f0f8a11"]
  }'
```

```json
{
  "id": "f242a3a8-bb49-4519-b2d7-7030ec40a873",
  "status": "draft",
  "revision": 1,
  "title": "Launch day",
  "renditions": [
    { "id": "34a57974-9b08-4ab6-afc7-083071941cce", "platform": "bluesky", "status": "draft" }
  ]
}
```

Keep the `id` and the `revision`. The `Idempotency-Key` header makes a retry safe: sending the same request again with the same key returns the same post instead of creating a second one.

## 5. Check it {#validate}

```sh
curl {{API}}/publications/f242a3a8-bb49-4519-b2d7-7030ec40a873/validate \
  -X POST \
  -H "Authorization: Bearer $POSTCC_TOKEN" \
  -H "Content-Type: application/json" \
  --data '{}'
```

```json
{ "valid": true, "issues": [] }
```

When `valid` is `false`, each issue names the account and what to fix, such as text that is too long for that platform.

## 6. Publish {#publish}

Send the latest `revision` as `expected_revision`.

```sh
curl {{API}}/publications/f242a3a8-bb49-4519-b2d7-7030ec40a873/publish-now \
  -X POST \
  -H "Authorization: Bearer $POSTCC_TOKEN" \
  -H "Content-Type: application/json" \
  -H "Idempotency-Key: launch-day-publish" \
  --data '{"expected_revision": 1}'
```

```json
{
  "publication_id": "f242a3a8-bb49-4519-b2d7-7030ec40a873",
  "job_id": "9c1b7f0e-5d2a-4b7e-8a31-6f2f0c9d4e55",
  "revision": 2
}
```

> **Publishing twice posts twice.** When you retry a publish, send the same `Idempotency-Key`. A new key for the same post can publish it again.

## 7. Read the result {#result}

Publishing runs in the background. Follow the job until its `status` is `completed` or `failed`:

```sh
curl {{API}}/jobs/9c1b7f0e-5d2a-4b7e-8a31-6f2f0c9d4e55 \
  -H "Authorization: Bearer $POSTCC_TOKEN"
```

Then read the post. Each rendition has its own `status`, and a published one has the link in `external_url`:

```sh
curl {{API}}/publications/f242a3a8-bb49-4519-b2d7-7030ec40a873 \
  -H "Authorization: Bearer $POSTCC_TOKEN"
```

Instead of asking again and again, add a [webhook](/webhooks/) and PostCC tells your server when each account's post is published or fails.

## Next {#next}

- [Schedule a post for later](/posts/#schedule)
- [Attach an image or a video](/media/)
- [Handle errors and retries](/reference/#errors)
