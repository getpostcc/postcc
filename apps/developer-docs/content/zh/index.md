---
title: PostCC 开发者文档
nav: 概览
description: 通过 PostCC 的 HTTP API、Webhook 和 MCP 服务，在自己的代码或 AI 助手中发布和安排作品。
---

# PostCC 开发者文档

您可以在自己的代码中发布、安排和跟踪作品，也可以交给 AI 助手完成。

## 可以做什么 {#what}

- **从自己的系统发布。** 通过 HTTP 创建作品、附上素材、选择账号，立即发布或在指定时间发布。
- **及时知道结果。** 作品发布成功、失败、已安排或取消安排时，Webhook 会通知您的服务器。
- **通过 AI 助手操作。** Claude、ChatGPT、Cursor 等助手连接 PostCC 后，可以按您的要求撰写、安排和查看作品。

## 三种接入方式 {#ways}

|                          | 适用场景                       | 身份验证方式                      |
| ------------------------ | ------------------------------ | --------------------------------- |
| [HTTP API](/quickstart/) | 脚本、后端服务、定时任务       | API 令牌                          |
| [Webhook](/webhooks/)    | 在作品发布成功或失败时作出响应 | 签名密钥，用于确认请求来自 PostCC |
| [MCP](/mcp/)             | 在您的工作区中工作的 AI 助手   | 在浏览器中登录您的 PostCC 账号    |

## 地址 {#addresses}

|                         | 地址                                     |
| ----------------------- | ---------------------------------------- |
| HTTP API                | `{{API}}`                                |
| MCP                     | `{{MCP}}`                                |
| 接口定义（OpenAPI 3.1） | [`{{DOCS}}/openapi.json`](/openapi.json) |

## API 中的名称 {#words}

- **工作区（Workspace）。** 作品、素材和已连接账号所在的空间。大多数请求用 `workspace_id` 指明工作区。
- **账号（Account）。** 连接到工作区的社交账号，例如一个 YouTube 频道。
- **Publication。** 即作品。应用中称为「作品」，API 中称为 `publication`。它包含文字、素材、发布时间和状态。
- **Rendition。** 作品在某一个账号上的版本。发往三个账号的作品有三个 rendition，各有自己的状态和链接。
- **任务（Job）。** PostCC 在后台执行的工作，例如发布。启动任务的请求会返回 `job_id`，可用于查询进度。

## 从这里开始 {#start}

1. [快速开始](/quickstart/)：创建令牌并发布第一个作品。
2. [API 令牌](/tokens/)：访问级别、有效期和令牌的保管。
3. [创建和发布作品](/posts/)：草稿、定时发布、结果和安全重试。
4. [上传素材](/media/)：为作品添加图片和视频。
5. [Webhook](/webhooks/)：事件、请求内容和签名校验。
6. [AI 助手（MCP）](/mcp/)：连接 Claude、ChatGPT、Cursor 等助手。
7. [接口参考](/reference/)：全部接口、错误和限制。

如有问题，请写信至 [{{EMAIL}}](mailto:{{EMAIL}})。
