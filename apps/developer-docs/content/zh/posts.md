---
title: 创建和发布作品
nav: 作品
description: 通过 PostCC API 创建草稿，安排发布时间或立即发布，读取每个账号的结果，并安全地重试。
---

# 创建和发布作品

作品从草稿开始。检查无误后，立即发布或安排发布时间，然后读取每个账号的结果。

您需要一个访问级别为 **REST API 读写**的令牌、`workspace_id` 和每个账号的 `id`，获取方法见[快速开始](/quickstart/)。

## 作品的结构 {#model}

API 将作品称为 **publication**，将作品在某一个账号上的版本称为 **rendition**。publication 包含文字、素材、发布时间和总体状态。每个 rendition 属于一个已连接的账号，有自己的状态，发布后还有自己的链接。

| 状态         | 含义                                              |
| ------------ | ------------------------------------------------- |
| `draft`      | 已保存，尚未安排发布                              |
| `scheduled`  | 等待发布时间                                      |
| `publishing` | 正在发送到平台                                    |
| `published`  | 已发布。rendition 的链接在 `external_url` 中      |
| `failed`     | 未能发布。rendition 在 `error_message` 中说明原因 |

## 创建草稿 {#create}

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

| 字段                 |                                                                                                                          |
| -------------------- | ------------------------------------------------------------------------------------------------------------------------ |
| `workspace_id`       | 必填。作品所属的工作区                                                                                                   |
| `title`              | 必填。作品在列表中显示的名称。YouTube 等带标题的平台，其标题取自各自的 rendition                                         |
| `content_profile`    | 必填。作品的类型：`short_text`、`image_post`、`carousel`、`short_video`、`long_video`、`thread`、`story` 或 `link_share` |
| `source_text`        | 必填。所有账号共用的初始文字                                                                                             |
| `social_account_ids` | 要发布到的账号。PostCC 为每个账号创建一个 rendition。不填则创建不含账号的草稿                                            |
| `media`              | 图片或视频，格式为 `[{"media_id": "...", "alt_text": "..."}]`。见[上传素材](/media/)                                     |
| `scheduled_at`       | 发布时间，采用 RFC 3339 格式，例如 `2027-01-05T09:00:00Z`                                                                |

返回的是已保存的作品，包含 `id`、`revision` 和各个 rendition。

## 修改作品 {#update}

发送需要修改的字段，并将您最近一次看到的 `revision` 作为 `expected_revision` 一并发送：

```sh
curl {{API}}/publications/PUBLICATION_ID \
  -X PUT \
  -H "Authorization: Bearer $POSTCC_TOKEN" \
  -H "Content-Type: application/json" \
  -H "Idempotency-Key: launch-day-edit-1" \
  --data '{"expected_revision": 1, "source_text": "The new import flow is live today."}'
```

如果在该版本之后有人修改过作品，请求会返回 `409`，不会覆盖任何内容。请重新读取作品，在最新内容上应用您的修改，再用新的 revision 发送。

如需为某个账号单独设置文字、标题或选项，请通过 `PUT /publications/{id}/renditions` 替换它的 rendition。[接口定义](/openapi.json)列出了全部字段。

## 发布前检查 {#validate}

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

`severity` 为 `error` 的问题会阻止发布。`scope_id` 是问题所在的 rendition。安排发布和立即发布时会执行同样的检查，未通过的作品会被拒绝。

## 立即发布 {#publish}

```sh
curl {{API}}/publications/PUBLICATION_ID/publish-now \
  -X POST \
  -H "Authorization: Bearer $POSTCC_TOKEN" \
  -H "Content-Type: application/json" \
  -H "Idempotency-Key: launch-day-publish" \
  --data '{"expected_revision": 2}'
```

返回内容包含 `job_id` 和新的 `revision`。返回 `200` 表示 PostCC 已接受这项工作，并不表示每个平台都已发布成功，请[查看结果](#result)。

## 安排在以后发布 {#schedule}

在创建或修改作品时设置 `scheduled_at`，然后将作品加入排期：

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

发布时间必须晚于当前时间。由此启动的任务在该时间到来之前一直处于 `pending` 状态，因此不必等待它：请使用 [Webhook](/webhooks/)，或稍后读取作品。

如需取消安排，请将作品最新的 revision 作为 `expected_revision` 发送到 `POST /publications/{id}/cancel`。作品回到 `draft` 状态，发布时间被清除。

如果不想自行选择时间，`GET /posting-schedules/next-slot?workspace_id=...` 会返回工作区发布时间表中的下一个空闲时间。

## 查看结果 {#result}

```sh
curl {{API}}/publications/PUBLICATION_ID \
  -H "Authorization: Bearer $POSTCC_TOKEN"
```

请查看每个 rendition：

| 字段                       |                                                         |
| -------------------------- | ------------------------------------------------------- |
| `status`                   | `published`、`failed`，或仍为 `scheduled`、`publishing` |
| `external_url`             | 已发布内容的链接                                        |
| `error_message`            | 失败原因的文字说明                                      |
| `error_kind`、`error_code` | 同一原因的代码形式，供程序判断                          |
| `error_retryable`          | 为 `true` 时，重试可能成功，例如平台故障恢复之后        |

可能出现一个账号失败而其他账号发布成功的情况。`POST /publications/{id}/retry-failed` 只重试失败的账号，不影响已发布的账号。

`GET /publications/{id}/events` 按时间顺序列出作品经历的事件。

## 列出作品 {#list}

```sh
curl "{{API}}/publications?workspace_id=$WORKSPACE_ID&activity_bucket=scheduled&limit=20" \
  -H "Authorization: Bearer $POSTCC_TOKEN" -i
```

`activity_bucket` 可取 `all`、`scheduled`、`published`、`failed` 或 `draft`。还有更多作品时，响应头 `X-Has-More` 为 `true`，`X-Next-Cursor` 的值即下一页请求中 `cursor` 参数的值。

## 安全地重试 {#retries}

- **每个写入请求都发送 `Idempotency-Key`。** 每一项操作使用一个键，例如 `launch-day-publish`。用同一个键再次发送同一请求，返回的是第一次的结果。同一个键搭配不同的请求内容，会被 `409` 拒绝。
- **超时或返回 `5xx` 之后，不要猜测结果。** 请用同一个键再次发送同一请求，或者先读取作品，确认已保存的内容。
- **每次修改都发送 `expected_revision`。** 这样可以避免程序覆盖他人在应用中所做的修改。
