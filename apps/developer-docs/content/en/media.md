---
title: Upload media
nav: Media
description: Upload an image or a video to PostCC over the API in three requests and attach it to a post.
---

# Upload media

An upload takes three requests: start it, send the file, finish it. The result is a `media_id` you attach to a post.

You need a token with **REST API read and change** access, your `workspace_id`, and `curl` and `jq`.

## 1. Start the upload {#start}

```sh
SESSION="$(curl {{API}}/media/upload-session \
  -X POST \
  -H "Authorization: Bearer $POSTCC_TOKEN" \
  -H "Content-Type: application/json" \
  -H "Idempotency-Key: cover-upload-1" \
  --data '{
    "workspace_id": "'"$WORKSPACE_ID"'",
    "filename": "cover.png",
    "mime_type": "image/png",
    "size": 48231,
    "alt_text": "The import screen with the finished file list"
  }')"
MEDIA_ID="$(printf '%s' "$SESSION" | jq -r '.media_id')"
```

`size` is the file's size in bytes. The answer has `media_id`, `deduped` and an `upload` object that says where and how to send the file.

If the Workspace already has this exact file, `deduped` is `true`: use the `media_id` and skip the next two steps.

## 2. Send the file {#send}

Use the method, the address and the headers from `upload`, exactly as given.

```sh
METHOD="$(printf '%s' "$SESSION" | jq -r '.upload.method')"
URL="$(printf '%s' "$SESSION" | jq -r '.upload.url')"
HEADERS=()
while IFS= read -r header; do HEADERS+=(-H "$header"); done \
  < <(printf '%s' "$SESSION" | jq -r '.upload.headers | to_entries[] | "\(.key): \(.value)"')

case "$URL" in
  /*) curl "{{APP}}$URL" -X "$METHOD" -H "Authorization: Bearer $POSTCC_TOKEN" "${HEADERS[@]}" --data-binary @cover.png ;;
  *)  curl "$URL" -X "$METHOD" "${HEADERS[@]}" --data-binary @cover.png ;;
esac
```

> **Never send your token to another host.** An address that starts with `/` is PostCC and takes your token. An address that starts with `https://` is file storage: send it only the headers PostCC gave you.

## 3. Finish the upload {#finish}

```sh
curl {{API}}/media/upload-session/$MEDIA_ID/complete \
  -X POST \
  -H "Authorization: Bearer $POSTCC_TOKEN" \
  -H "Content-Type: application/json" \
  --data '{"workspace_id": "'"$WORKSPACE_ID"'"}'
```

PostCC checks the file and prepares it. Use the `id` in the answer as the `media_id` of a post.

For a large video, add `"accept_pending": true`. When the file is larger than 512 MiB, the answer is then `202` with a `Retry-After` header while PostCC checks the file in the background: send the same request again after that many seconds, until it answers `200`.

A file larger than 5 GB is sent in parts. Add `"accept_multipart": true` when you start the upload, and follow `upload.multipart` in the answer.

## Attach it to a post {#attach}

```sh
curl {{API}}/publications \
  -X POST \
  -H "Authorization: Bearer $POSTCC_TOKEN" \
  -H "Content-Type: application/json" \
  -H "Idempotency-Key: cover-post-1" \
  --data '{
    "workspace_id": "'"$WORKSPACE_ID"'",
    "title": "New import screen",
    "content_profile": "image_post",
    "source_text": "Importing is faster now.",
    "social_account_ids": ["ACCOUNT_ID"],
    "media": [{ "media_id": "'"$MEDIA_ID"'" }]
  }'
```

Each platform has its own limits for size, length and format. [Checking the post](/posts/#validate) tells you which account a file does not fit, before anything is published.

## List what is uploaded {#list}

```sh
curl "{{API}}/media?workspace_id=$WORKSPACE_ID" \
  -H "Authorization: Bearer $POSTCC_TOKEN"
```
