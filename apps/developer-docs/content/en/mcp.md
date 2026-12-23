---
title: AI assistants (MCP)
nav: AI assistants (MCP)
description: Connect Claude, ChatGPT, Codex, Cursor or another AI assistant to PostCC over MCP, choose what it may do, and remove its access.
---

# AI assistants (MCP)

PostCC has an MCP server. An AI assistant that connects to it can look at your accounts and posts, write and schedule posts, upload media and read results when you ask it to.

## The address {#address}

There is one address for every assistant:

```text
{{MCP}}
```

## How connecting works {#connect}

1. Add the address in your assistant. The steps for each one are below.
2. The assistant opens PostCC in your browser. Sign in.
3. Under **What it may do**, choose **MCP read and change** or **MCP read-only**. Under **Workspace access**, choose the current Workspace or all of them.
4. Choose **Authorize**. The browser returns you to the assistant.

No token is copied anywhere. The assistant never sees your password or the keys of your social accounts.

| Choice                  | The assistant can                                                                      |
| ----------------------- | -------------------------------------------------------------------------------------- |
| **MCP read-only**       | Look at Workspaces, accounts, media, drafts, schedules and results. It changes nothing |
| **MCP read and change** | Also create and edit posts, upload media, schedule, publish and reply                  |

Start with read-only when you are trying an assistant out.

## Claude Code {#claude-code}

```sh
claude mcp add --transport http --scope user postcc {{MCP}}
```

Start Claude Code, type `/mcp`, choose `postcc`, and sign in and authorize in the browser.

## Claude on the web and Claude Desktop {#claude}

1. Open **Settings**, then **Connectors**. Some versions say **Customize**, then **Connectors**.
2. Choose **Add custom connector**. Name it `PostCC` and enter the address. Leave the optional client fields empty.
3. Sign in to PostCC and authorize in the page that opens.
4. Turn PostCC on in the conversation's connector switch.

On a team plan, an organization admin may have to allow custom connectors first.

## ChatGPT {#chatgpt}

1. Under **Settings**, **Security and login**, turn on **Developer mode**. A workspace admin may have to allow it.
2. Open <https://chatgpt.com/plugins>, choose the plus sign, and name the app `PostCC`.
3. Enter the address and create it. Look over the tools it found.
4. Sign in to PostCC and authorize.

## Codex {#codex}

In the desktop app: **Settings**, **MCP servers**, **Add server**, choose **Streamable HTTP**, enter the address, save and restart. Then choose **Authenticate** beside PostCC.

On the command line, add this to `~/.codex/config.toml`:

```toml
[mcp_servers.postcc]
url = "{{MCP}}"
```

Then run `codex mcp login postcc`, sign in and authorize in the browser, and start a new session.

## Cursor {#cursor}

Add PostCC to `~/.cursor/mcp.json`, or to `.cursor/mcp.json` in a project:

```json
{
  "mcpServers": {
    "postcc": {
      "url": "{{MCP}}"
    }
  }
}
```

Open **Settings**, **MCP**, and sign in beside `postcc`.

## Other assistants {#others}

Any assistant that supports MCP over HTTP with browser sign-in (OAuth) works the same way: give it the address and sign in when it asks.

For one that cannot open a browser, such as a script on a server, create a token instead. Open **Settings**, **Developer access**, create a token with **MCP read-only** or **MCP read and change** access, and send it as a bearer token:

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

## Try it {#try}

Ask the assistant:

- "Which accounts are connected to my PostCC Workspace?"
- "Draft a post about our launch for every account, and show me before you schedule anything."
- "What failed to publish this week, and why?"

An assistant with read and change access can publish. Ask it to show you the draft first, and check the accounts and the time before you say yes.

## See and remove access {#remove}

Every assistant you authorized is listed under **Settings**, **Developer access**, with when it was last used. **Recent MCP activity** on the same page lists what assistants did. Choose **Remove access** beside one to stop it at once.

## If something goes wrong {#trouble}

| What you see                                  | What to do                                                                                                             |
| --------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------- |
| The browser never opens                       | Copy the sign-in link the assistant prints and open it yourself                                                        |
| "Unauthorized" after a while                  | Sign in again from the assistant. Access you removed in PostCC does not come back by itself                            |
| The assistant says it may not change anything | It was authorized as read-only. Remove its access and connect it again with **MCP read and change**                    |
| It cannot see a Workspace                     | It was authorized for one Workspace. Connect it again and choose **All workspaces**, or switch to that Workspace first |
