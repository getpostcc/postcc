---
title: 上传素材
nav: 素材
description: 通过三个请求将图片或视频上传到 PostCC，并添加到作品中。
---

# 上传素材

上传需要三个请求：开始上传、发送文件、完成上传。最终得到一个 `media_id`，可添加到作品中。

您需要一个访问级别为 **REST API 读写**的令牌、`workspace_id`，以及 `curl` 和 `jq`。

## 1. 开始上传 {#start}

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

`size` 是文件的字节数。返回内容包含 `media_id`、`deduped`，以及说明文件应发往何处、如何发送的 `upload` 对象。

如果工作区中已有完全相同的文件，`deduped` 为 `true`：直接使用该 `media_id`，跳过后面两步。

## 2. 发送文件 {#send}

请完全按照 `upload` 给出的方法、地址和请求头发送。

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

> **切勿将令牌发送到其他主机。** 以 `/` 开头的地址属于 PostCC，需要携带令牌。以 `https://` 开头的地址是文件存储服务，只应发送 PostCC 给出的请求头。

## 3. 完成上传 {#finish}

```sh
curl {{API}}/media/upload-session/$MEDIA_ID/complete \
  -X POST \
  -H "Authorization: Bearer $POSTCC_TOKEN" \
  -H "Content-Type: application/json" \
  --data '{"workspace_id": "'"$WORKSPACE_ID"'"}'
```

PostCC 会检查并处理文件。返回内容中的 `id` 即可用作作品的 `media_id`。

上传较大的视频时，请加上 `"accept_pending": true`。文件超过 512 MiB 时，PostCC 在后台检查文件，请求返回 `202` 并带有 `Retry-After` 响应头：请在该秒数之后再次发送同一请求，直到返回 `200`。

超过 5 GB 的文件需要分片发送。开始上传时请加上 `"accept_multipart": true`，并按照返回内容中的 `upload.multipart` 操作。

## 添加到作品 {#attach}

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

各平台对文件大小、时长和格式有各自的限制。[检查作品](/posts/#validate)会在发布之前指出文件不符合哪个账号的要求。

## 列出已上传的素材 {#list}

```sh
curl "{{API}}/media?workspace_id=$WORKSPACE_ID" \
  -H "Authorization: Bearer $POSTCC_TOKEN"
```
