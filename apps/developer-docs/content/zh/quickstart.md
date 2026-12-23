---
title: 快速开始
nav: 快速开始
description: 创建 PostCC API 令牌，找到工作区和账号，用 curl 发布第一个作品。
---

# 快速开始

创建令牌，找到工作区和账号，然后创建并发布一个作品。整个过程大约需要十分钟。

您需要一个至少连接了一个社交账号的 PostCC 账号，以及 `curl`。

## 1. 创建令牌 {#token}

1. 打开**设置**，进入**开发者访问**。如果设置菜单中没有**开发者访问**，请打开 **AI 助手**，再选择该页面底部的**开发者访问**。
2. 在**新令牌名称**中，以使用该令牌的程序命名。
3. 在**访问级别**中选择 **REST API 读写**。
4. 选择**创建令牌**并复制令牌。令牌只显示一次。

请将令牌保存在环境变量中，不要写进代码：

```sh
export POSTCC_TOKEN="在此粘贴令牌"
```

## 2. 找到工作区 {#workspace}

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

实际返回的字段多于此处所列。请记下 `id`：

```sh
export WORKSPACE_ID="559e2845-f63d-41e0-8c56-acc4e61b5872"
```

## 3. 列出已连接的账号 {#accounts}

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

发布到某个账号时，将它的 `id` 填入 `social_account_ids`。

## 4. 创建作品 {#create}

创建作品只会保存一份草稿，此时不会发布任何内容。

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

请记下 `id` 和 `revision`。`Idempotency-Key` 请求头使重试变得安全：用同一个键再次发送同一请求，返回的是同一个作品，不会创建第二个。

## 5. 检查作品 {#validate}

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

当 `valid` 为 `false` 时，每个问题都会指明对应的账号和需要修改的地方，例如文字超过了该平台的长度上限。

## 6. 发布 {#publish}

将最新的 `revision` 作为 `expected_revision` 发送。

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

> **发布两次就会出现两条内容。** 重试发布请求时，请发送相同的 `Idempotency-Key`。对同一个作品使用新的键，可能会再次发布。

## 7. 查看结果 {#result}

发布在后台进行。请查询任务，直到它的 `status` 变为 `completed` 或 `failed`：

```sh
curl {{API}}/jobs/9c1b7f0e-5d2a-4b7e-8a31-6f2f0c9d4e55 \
  -H "Authorization: Bearer $POSTCC_TOKEN"
```

然后读取作品。每个 rendition 都有自己的 `status`，已发布的 rendition 在 `external_url` 中给出链接：

```sh
curl {{API}}/publications/f242a3a8-bb49-4519-b2d7-7030ec40a873 \
  -H "Authorization: Bearer $POSTCC_TOKEN"
```

您也可以添加一个 [Webhook](/webhooks/)，不必反复查询：每个账号发布成功或失败时，PostCC 会通知您的服务器。

## 接下来 {#next}

- [安排作品在以后发布](/posts/#schedule)
- [添加图片或视频](/media/)
- [处理错误和重试](/reference/#errors)
