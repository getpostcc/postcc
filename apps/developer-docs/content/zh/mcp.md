---
title: AI 助手（MCP）
nav: AI 助手（MCP）
description: 通过 MCP 将 Claude、ChatGPT、Codex、Cursor 等 AI 助手连接到 PostCC，选择它可以做什么，以及移除它的访问权限。
---

# AI 助手（MCP）

PostCC 提供 MCP 服务。AI 助手连接之后，可以按您的要求查看账号和作品、撰写和安排作品、上传素材并读取结果。

## 地址 {#address}

所有助手使用同一个地址：

```text
{{MCP}}
```

## 连接的过程 {#connect}

1. 在助手中添加上述地址。各助手的具体步骤见下文。
2. 助手会在浏览器中打开 PostCC。请登录。
3. 在**允许它做什么**中选择 **MCP 读写**或 **MCP 只读**。在**工作区访问范围**中选择当前工作区或所有工作区。
4. 选择**授权**。浏览器会返回助手。

整个过程不需要复制任何令牌。助手不会看到您的密码，也不会看到您社交账号的密钥。

| 选项         | 助手可以                                                       |
| ------------ | -------------------------------------------------------------- |
| **MCP 只读** | 查看工作区、账号、素材、草稿、排期和结果，不能改动任何内容     |
| **MCP 读写** | 除此之外，还可以创建和编辑作品、上传素材、安排发布、发布和回复 |

初次试用某个助手时，建议先选择只读。

## Claude Code {#claude-code}

```sh
claude mcp add --transport http --scope user postcc {{MCP}}
```

启动 Claude Code，输入 `/mcp`，选择 `postcc`，然后在浏览器中登录并授权。

## Claude 网页版和 Claude Desktop {#claude}

1. 打开 **Settings**，进入 **Connectors**。部分版本的路径是 **Customize**，再进入 **Connectors**。
2. 选择 **Add custom connector**。名称填写 `PostCC`，并输入上述地址。可选的客户端字段留空。
3. 在打开的页面中登录 PostCC 并授权。
4. 在对话的连接器开关中启用 PostCC。

使用团队版时，可能需要组织管理员先允许自定义连接器。

## ChatGPT {#chatgpt}

1. 在 **Settings** 的 **Security and login** 中开启 **Developer mode**。可能需要工作区管理员先允许。
2. 打开 <https://chatgpt.com/plugins>，选择加号，将应用命名为 `PostCC`。
3. 输入上述地址并创建。请查看它发现的工具。
4. 登录 PostCC 并授权。

## Codex {#codex}

桌面应用：依次进入 **Settings**、**MCP servers**、**Add server**，选择 **Streamable HTTP**，输入上述地址，保存并重新启动。然后选择 PostCC 旁边的 **Authenticate**。

命令行：将以下内容加入 `~/.codex/config.toml`：

```toml
[mcp_servers.postcc]
url = "{{MCP}}"
```

然后运行 `codex mcp login postcc`，在浏览器中登录并授权，再开始新的会话。

## Cursor {#cursor}

将 PostCC 加入 `~/.cursor/mcp.json`，或者项目中的 `.cursor/mcp.json`：

```json
{
  "mcpServers": {
    "postcc": {
      "url": "{{MCP}}"
    }
  }
}
```

打开 **Settings**，进入 **MCP**，在 `postcc` 旁边登录。

## 其他助手 {#others}

凡是支持通过 HTTP 使用 MCP、并支持浏览器登录（OAuth）的助手，连接方式都相同：填入上述地址，在它提示时登录。

对于无法打开浏览器的程序，例如服务器上的脚本，请改用令牌。打开**设置**，进入**开发者访问**，创建访问级别为 **MCP 只读**或 **MCP 读写**的令牌，并作为 Bearer 令牌发送：

```json
{
  "mcpServers": {
    "postcc": {
      "url": "{{MCP}}",
      "headers": { "Authorization": "Bearer ${env:POSTCC_MCP_TOKEN}" }
    }
  }
}
```

## 试一试 {#try}

可以这样问助手：

- 「我的 PostCC 工作区连接了哪些账号？」
- 「为每个账号起草一篇关于新品发布的作品，安排之前先给我看。」
- 「这个星期有哪些作品发布失败？原因是什么？」

拥有读写权限的助手可以发布作品。请让它先展示草稿，在确认账号和时间无误之后再同意。

## 查看和移除访问权限 {#remove}

您授权过的每个助手都列在**设置**的**开发者访问**中，并显示最近一次使用的时间。同一页面的**最近 MCP 动态**列出助手执行过的操作。选择某个助手旁边的**移除访问权限**，即可立即终止它的访问。

## 遇到问题时 {#trouble}

| 现象                               | 处理方法                                                                               |
| ---------------------------------- | -------------------------------------------------------------------------------------- |
| 浏览器没有打开                     | 复制助手给出的登录链接，自行在浏览器中打开                                             |
| 使用一段时间后提示「Unauthorized」 | 在助手中重新登录。在 PostCC 中移除的访问权限不会自行恢复                               |
| 助手表示无权改动内容               | 它获得的是只读授权。请移除它的访问权限，再以 **MCP 读写**重新连接                      |
| 助手看不到某个工作区               | 它只获得了一个工作区的授权。请重新连接并选择**所有工作区**，或者先切换到该工作区再连接 |
