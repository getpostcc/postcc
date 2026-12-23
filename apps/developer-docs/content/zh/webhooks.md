---
title: Webhook
nav: Webhook
description: 让 PostCC 在作品发布成功、失败、已安排或取消安排时请求您的服务器，并校验每个请求确实来自 PostCC。
---

# Webhook

Webhook 是您服务器上的一个地址。作品发布成功、失败、已安排或取消安排时，PostCC 会向该地址发送请求，您的代码不必反复查询。

## 添加 Webhook {#add}

只有工作区的管理员可以管理该工作区的 Webhook。每个工作区最多保留 5 个。

1. 打开**设置**，进入**开发者访问**，找到 **Webhook**。
2. 在**地址**中输入一个以 `https://` 开头的公开地址。
3. 在**事件**中选择需要接收的事件。
4. 选择**添加 Webhook**，并复制**签名密钥**。密钥只显示一次。
5. 选择**发送测试**，确认您的服务器能够应答。结果显示在**最近的请求**中。

也可以通过 API 添加，需使用管理员创建的、访问级别为 **REST API 读写**的令牌：

```sh
curl {{API}}/workspaces/$WORKSPACE_ID/webhooks \
  -X POST \
  -H "Authorization: Bearer $POSTCC_TOKEN" \
  -H "Content-Type: application/json" \
  --data '{
    "url": "https://example.com/postcc",
    "event_types": ["post.published", "post.failed"]
  }'
```

```json
{
  "webhook": {
    "id": "6f0a2a35-8f55-4c36-9b0b-2f8a7d2d1c10",
    "url": "https://example.com/postcc",
    "event_types": ["post.failed", "post.published"],
    "created_at": "2027-01-02T09:00:00Z"
  },
  "signing_secret": "whsec_..."
}
```

## 事件 {#events}

| 事件             | 发送时机                                                        |
| ---------------- | --------------------------------------------------------------- |
| `post.published` | 作品已在某一个账号上发布。发往三个账号的作品会发送三次          |
| `post.failed`    | 作品在某一个账号上发布失败，或者作品根本未能发出                |
| `post.scheduled` | 作品已加入排期                                                  |
| `post.cancelled` | 已安排的作品被取消安排                                          |
| `ping`           | 您选择了**发送测试**。无论订阅了哪些事件，每个 Webhook 都会收到 |

## 请求的内容 {#request}

PostCC 发送 `POST` 请求，请求体为 JSON，并带有以下请求头：

| 请求头               |                                                           |
| -------------------- | --------------------------------------------------------- |
| `X-PostCC-Event`     | 事件，例如 `post.published`                               |
| `X-PostCC-Delivery`  | 本次请求的 ID。PostCC 重试时保持不变                      |
| `X-PostCC-Timestamp` | 本次尝试的发送时间，例如 `2027-01-02T09:00:05.123456789Z` |
| `X-PostCC-Signature` | `v1=` 加上本次尝试的签名。见[校验签名](#signature)        |
| `User-Agent`         | `PostCC-Webhooks/1.0`                                     |

作品在一个账号上发布成功：

```json
{
  "id": "0d4ad4f5-0bd1-4866-bde3-59abf56ec28f",
  "type": "post.published",
  "created_at": "2027-01-02T09:00:05Z",
  "workspace_id": "559e2845-f63d-41e0-8c56-acc4e61b5872",
  "publication_id": "f242a3a8-bb49-4519-b2d7-7030ec40a873",
  "title": "Launch day",
  "destination": {
    "rendition_id": "34a57974-9b08-4ab6-afc7-083071941cce",
    "platform": "youtube",
    "account_id": "0b6f1c5e-7a51-4c0e-9d0a-3f1f6f0f8a11",
    "account_name": "Seaside Studio",
    "url": "https://youtu.be/abc",
    "external_id": "abc"
  }
}
```

发布失败时会多出 `error`，并且没有链接：

```json
{
  "id": "5b0f6f2c-1c0b-4e0f-8a8b-9d1a1e0c7a21",
  "type": "post.failed",
  "created_at": "2027-01-02T09:00:05Z",
  "workspace_id": "559e2845-f63d-41e0-8c56-acc4e61b5872",
  "publication_id": "f242a3a8-bb49-4519-b2d7-7030ec40a873",
  "title": "Launch day",
  "destination": {
    "rendition_id": "34a57974-9b08-4ab6-afc7-083071941cce",
    "platform": "youtube",
    "account_id": "0b6f1c5e-7a51-4c0e-9d0a-3f1f6f0f8a11",
    "account_name": "Seaside Studio"
  },
  "error": { "kind": "auth", "code": "token_expired", "retryable": false }
}
```

| 字段                                      |                                                                                                              |
| ----------------------------------------- | ------------------------------------------------------------------------------------------------------------ |
| `id`                                      | 事件的 ID。可用来忽略已经处理过的事件                                                                        |
| `type`                                    | 事件                                                                                                         |
| `created_at`                              | 事件发生的时间                                                                                               |
| `workspace_id`、`publication_id`、`title` | 工作区和作品                                                                                                 |
| `destination`                             | 事件所涉及的账号。`post.scheduled`、`post.cancelled`，以及尚未尝试任何账号就已失败的情况下没有此字段         |
| `destination.url`                         | 已发布内容的链接，见于 `post.published`                                                                      |
| `error.retryable`                         | 为 `true` 时表示失败是暂时的。PostCC 可能自行重试；之后如果收到同一账号的 `post.published`，说明已经发布成功 |
| `scheduled_at`                            | 作品安排的发布时间，见于 `post.scheduled`                                                                    |

如需作品的完整内容，请读取 `GET /publications/{publication_id}`。

## 校验签名 {#signature}

任何人都可以向公开地址发送请求。签名可以证明请求来自 PostCC，并且在传输途中没有被改动。

签名的计算方法：以签名密钥为密钥，对「时间戳、一个英文句点、原样收到的请求体」计算 HMAC-SHA256，并以十六进制表示：

```text
signature = hex( HMAC-SHA256( secret, X-PostCC-Timestamp + "." + body ) )
X-PostCC-Signature: v1=<signature>
```

请对请求体的原始字节计算签名，不要先解析 JSON。签名不一致，或者时间戳距当前时间超过五分钟的请求，应当拒绝。

Node.js：

```js
import { createHmac, timingSafeEqual } from "node:crypto";
import express from "express";

const app = express();
const secret = process.env.POSTCC_WEBHOOK_SECRET;

// 计算签名需要原始请求体，因此不要在此路由之前解析 JSON。
app.post("/postcc", express.raw({ type: "application/json" }), (req, res) => {
  const timestamp = req.get("X-PostCC-Timestamp") ?? "";
  const hmac = createHmac("sha256", secret).update(`${timestamp}.`).update(req.body);
  const expected = Buffer.from(`v1=${hmac.digest("hex")}`);
  const received = Buffer.from(req.get("X-PostCC-Signature") ?? "");
  const sameLength = received.length === expected.length;
  const genuine = sameLength && timingSafeEqual(received, expected);
  const fresh = Math.abs(Date.now() - Date.parse(timestamp)) < 5 * 60 * 1000;
  if (!genuine || !fresh) return res.sendStatus(401);

  const event = JSON.parse(req.body);
  if (event.type === "post.published") console.log("live:", event.destination.url);
  res.sendStatus(204);
});

app.listen(3000);
```

Python：

```python
import hashlib, hmac, json, os
from datetime import datetime, timezone
from flask import Flask, request

app = Flask(__name__)
secret = os.environ["POSTCC_WEBHOOK_SECRET"].encode()

@app.post("/postcc")
def postcc():
    timestamp = request.headers.get("X-PostCC-Timestamp", "")
    body = request.get_data()  # 原始字节，未经任何解析
    signed = timestamp.encode() + b"." + body
    expected = "v1=" + hmac.new(secret, signed, hashlib.sha256).hexdigest()
    received = request.headers.get("X-PostCC-Signature", "")
    try:
        # 精确到秒即可；时间戳为 UTC 时间。
        sent = datetime.fromisoformat(timestamp[:19]).replace(tzinfo=timezone.utc)
        fresh = abs((datetime.now(timezone.utc) - sent).total_seconds()) < 300
    except ValueError:
        fresh = False
    if not fresh or not hmac.compare_digest(received, expected):
        return "", 401

    event = json.loads(body)
    if event["type"] == "post.published":
        print("live:", event["destination"]["url"])
    return "", 204
```

## 应答与重试 {#retries}

- **请在 15 秒内以 `2xx` 状态应答。** 耗时的工作请在应答之后进行。
- **其他状态一律视为失败**，没有应答也视为失败。PostCC 会在稍后重试，总共最多尝试 8 次。
- **同一事件可能收到不止一次。** 请用 `X-PostCC-Delivery` 或事件的 `id` 忽略已经处理过的事件。
- **事件到达的顺序可能与发生的顺序不同。** 顺序重要时，请比较 `created_at`，或者读取作品。

## 查看已发送的请求 {#deliveries}

Webhook 下方的**最近的请求**列出最近发送的请求及您的服务器的应答：**已送达**及状态码、**失败**及状态码，或者**地址无法访问**。

通过 API 查看：

```sh
curl {{API}}/workspaces/$WORKSPACE_ID/webhooks/deliveries \
  -H "Authorization: Bearer $POSTCC_TOKEN"
```

```json
[
  {
    "id": "c2a0f1de-58a4-4a0e-a8a8-0d3b2d1f0e11",
    "webhook_id": "6f0a2a35-8f55-4c36-9b0b-2f8a7d2d1c10",
    "event_type": "post.published",
    "status": "delivered",
    "response_status": 204,
    "attempts": 1,
    "created_at": "2027-01-02T09:00:05Z",
    "delivered_at": "2027-01-02T09:00:06Z"
  }
]
```

`status` 可取 `pending`、`delivered`、`failed` 或 `cancelled`。无法连接到您的服务器时，`response_status` 为 `0`。

## 通过 API 管理 Webhook {#api}

| 请求                                                 |                                                  |
| ---------------------------------------------------- | ------------------------------------------------ |
| `GET /workspaces/{workspace_id}/webhooks`            | 列出 Webhook、可选的事件和数量上限               |
| `POST /workspaces/{workspace_id}/webhooks`           | 添加一个 Webhook。返回内容包含签名密钥，仅此一次 |
| `POST /workspaces/{workspace_id}/webhooks/{id}/test` | 发送一个 `ping`                                  |
| `GET /workspaces/{workspace_id}/webhooks/deliveries` | 最近的请求及其结果                               |
| `DELETE /workspaces/{workspace_id}/webhooks/{id}`    | 删除一个 Webhook。PostCC 立即停止向它发送请求    |

如需更改 Webhook 的地址或事件，请删除后重新添加。新的 Webhook 有新的签名密钥。
