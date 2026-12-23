---
title: Webhooks
nav: Webhooks
description: Have PostCC call your server when a post is published, fails, is scheduled or is cancelled, and check that each request is from PostCC.
---

# Webhooks

A webhook is an address on your server. PostCC sends it a request when a post is published, fails, is scheduled or is cancelled, so your code does not have to keep asking.

## Add a webhook {#add}

Only admins of a Workspace manage its webhooks. A Workspace keeps up to 5.

1. Open **Settings**, then **Developer access**, and find **Webhooks**.
2. Under **Address**, enter a public address that starts with `https://`.
3. Under **Events**, choose what to hear about.
4. Choose **Add webhook** and copy the **signing secret**. It is shown once.
5. Choose **Send test** to check that your server answers. The result appears under **Recent requests**.

Or over the API, with a token of an admin that has **REST API read and change** access:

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

## Events {#events}

| Event            | Sent when                                                                           |
| ---------------- | ----------------------------------------------------------------------------------- |
| `post.published` | A post is live on one account. A post sent to three accounts sends this three times |
| `post.failed`    | Publishing failed on one account, or the post could not be sent at all              |
| `post.scheduled` | A post was put on the schedule                                                      |
| `post.cancelled` | A scheduled post was taken off the schedule                                         |
| `ping`           | You chose **Send test**. Every webhook receives it, whatever its events             |

## What a request looks like {#request}

PostCC sends a `POST` with a JSON body and these headers:

| Header               |                                                                                |
| -------------------- | ------------------------------------------------------------------------------ |
| `X-PostCC-Event`     | The event, such as `post.published`                                            |
| `X-PostCC-Delivery`  | The id of this request. It stays the same when PostCC tries again              |
| `X-PostCC-Timestamp` | When this attempt was sent, such as `2027-01-02T09:00:05.123456789Z`           |
| `X-PostCC-Signature` | `v1=` and the signature of this attempt. See [Check the signature](#signature) |
| `User-Agent`         | `PostCC-Webhooks/1.0`                                                          |

A post published on one account:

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

A failure adds `error` and has no link:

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

| Field                                     |                                                                                                                                               |
| ----------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------- |
| `id`                                      | The id of the event. Use it to ignore an event you already handled                                                                            |
| `type`                                    | The event                                                                                                                                     |
| `created_at`                              | When it happened                                                                                                                              |
| `workspace_id`, `publication_id`, `title` | The Workspace and the post                                                                                                                    |
| `destination`                             | The account this is about. Absent for `post.scheduled`, `post.cancelled` and a failure before any account was tried                           |
| `destination.url`                         | The link to the published post, for `post.published`                                                                                          |
| `error.retryable`                         | `true` when the failure is temporary. PostCC may try again by itself, and a later `post.published` for the same account means it went through |
| `scheduled_at`                            | The time the post is scheduled for, in `post.scheduled`                                                                                       |

For the whole post, read `GET /publications/{publication_id}`.

## Check the signature {#signature}

Anyone can send a request to a public address. The signature proves a request is from PostCC and was not changed on the way.

The signature is the HMAC-SHA256, written in hex, of the timestamp, a dot and the request body exactly as received, with your signing secret as the key:

```text
signature = hex( HMAC-SHA256( secret, X-PostCC-Timestamp + "." + body ) )
X-PostCC-Signature: v1=<signature>
```

Compute it over the raw bytes of the body, before parsing the JSON. Refuse a request whose signature does not match or whose timestamp is more than five minutes old.

Node.js:

```js
import { createHmac, timingSafeEqual } from "node:crypto";
import express from "express";

const app = express();
const secret = process.env.POSTCC_WEBHOOK_SECRET;

// The raw body is needed for the signature, so do not parse JSON before this route.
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

Python:

```python
import hashlib, hmac, json, os
from datetime import datetime, timezone
from flask import Flask, request

app = Flask(__name__)
secret = os.environ["POSTCC_WEBHOOK_SECRET"].encode()

@app.post("/postcc")
def postcc():
    timestamp = request.headers.get("X-PostCC-Timestamp", "")
    body = request.get_data()  # the raw bytes, before any parsing
    signed = timestamp.encode() + b"." + body
    expected = "v1=" + hmac.new(secret, signed, hashlib.sha256).hexdigest()
    received = request.headers.get("X-PostCC-Signature", "")
    try:
        # Whole seconds are enough here; the timestamp is in UTC.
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

## Answer and retries {#retries}

- **Answer with a `2xx` status within 15 seconds.** Do slow work after you answer.
- **Anything else counts as a failure**, and so does no answer. PostCC then tries again later, up to 8 times in all.
- **You can receive an event more than once.** Use `X-PostCC-Delivery` or the event's `id` to ignore one you already handled.
- **Events can arrive out of order.** Compare `created_at`, or read the post, when order matters.

## See what was sent {#deliveries}

**Recent requests** under the webhooks lists the latest requests with what your server answered: **Delivered** with the status, **Failed** with the status, or **Address not reached**.

Over the API:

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

`status` is `pending`, `delivered`, `failed` or `cancelled`. `response_status` is `0` when your server could not be reached.

## Manage webhooks over the API {#api}

| Request                                              |                                                      |
| ---------------------------------------------------- | ---------------------------------------------------- |
| `GET /workspaces/{workspace_id}/webhooks`            | List the webhooks, the events on offer and the limit |
| `POST /workspaces/{workspace_id}/webhooks`           | Add one. The answer holds the signing secret, once   |
| `POST /workspaces/{workspace_id}/webhooks/{id}/test` | Send a `ping`                                        |
| `GET /workspaces/{workspace_id}/webhooks/deliveries` | The latest requests and their results                |
| `DELETE /workspaces/{workspace_id}/webhooks/{id}`    | Delete one. PostCC stops sending to it at once       |

To change a webhook's address or events, delete it and add a new one. The new one has a new signing secret.
