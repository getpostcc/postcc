import assert from "node:assert/strict";
import test from "node:test";

import { parsePage, renderMarkdown } from "../apps/developer-docs/src/markdown.mjs";
import {
  buildContract,
  documentedOperations,
  renderReference,
} from "../apps/developer-docs/src/reference.mjs";

// A contract small enough to read: one operation client libraries may call, one
// they may not, one webhook operation, and schemas both reached and unreached.
function contract() {
  const answer = (schema) => ({
    200: {
      content: { "application/json": { schema: { $ref: `#/components/schemas/${schema}` } } },
    },
  });
  return {
    openapi: "3.1.0",
    info: { title: "OpenPost API", version: "9.9.9" },
    servers: [{ url: "https://openpost.example/api/v1" }],
    paths: {
      "/publications": {
        post: {
          operationId: "create-publication",
          summary: "Create a publication",
          tags: ["Publications"],
          parameters: [{ name: "Idempotency-Key", in: "header" }],
          "x-openpost-automation": { exposure: "stable", access: "write" },
          responses: answer("Publication"),
        },
      },
      "/admin/secrets": {
        get: {
          operationId: "list-admin-secrets",
          summary: "List admin secrets",
          tags: ["Admin"],
          "x-openpost-automation": { exposure: "disabled", access: "read" },
          responses: answer("AdminSecret"),
        },
      },
      "/workspaces/{workspace_id}/webhooks": {
        get: {
          operationId: "list-workspace-webhooks",
          summary: "List the Workspace's webhooks",
          tags: ["Workspaces"],
          "x-openpost-automation": { exposure: "disabled", access: "read" },
          responses: answer("Webhook"),
        },
      },
    },
    components: {
      schemas: {
        Publication: {
          description: "A post in OpenPost Hosted",
          properties: {
            origin: { $ref: "#/components/schemas/Origin" },
          },
        },
        Origin: { properties: { type: { type: "string", enum: ["openpost"] } } },
        Webhook: { properties: { url: { type: "string" } } },
        AdminSecret: { properties: { value: { type: "string" } } },
      },
    },
  };
}

test("documents what the catalogue offers and the webhook operations, nothing else", () => {
  const operations = documentedOperations(contract());
  assert.deepEqual(
    operations.map(({ id, method, path, write, key }) => ({ id, method, path, write, key })),
    [
      { id: "create-publication", method: "POST", path: "/publications", write: true, key: true },
      {
        id: "list-workspace-webhooks",
        method: "GET",
        path: "/workspaces/{workspace_id}/webhooks",
        write: false,
        key: false,
      },
    ],
  );
});

test("the published contract holds the documented operations and no other name", () => {
  const source = contract();
  const published = buildContract(source, documentedOperations(source));
  assert.deepEqual(Object.keys(published.paths), [
    "/publications",
    "/workspaces/{workspace_id}/webhooks",
  ]);
  // Only what a documented operation reaches is described.
  assert.deepEqual(Object.keys(published.components.schemas).toSorted(), [
    "Origin",
    "Publication",
    "Webhook",
  ]);
  assert.equal(published.info.version, "9.9.9");
  const text = JSON.stringify(published);
  assert.doesNotMatch(text, /open[\s_-]?post(?!cc)/i);
  assert.doesNotMatch(text, /"x-/);
  assert.equal(published.components.schemas.Publication.description, "A post in PostCC");
  // A fixed value that carries the other name stays a string without its list.
  assert.deepEqual(published.components.schemas.Origin.properties.type, { type: "string" });
});

test("the endpoint tables need a summary in the page's language", () => {
  const operations = documentedOperations(contract());
  const labels = {
    reference: {
      method: "请求",
      does: "作用",
      access: "令牌需要",
      readAccess: "只读",
      writeAccess: "读写",
      key: "带键",
    },
  };
  const zh = { code: "zh" };
  const html = renderReference(zh, labels, operations, {
    "create-publication": "创建作品",
    "list-workspace-webhooks": "列出 Webhook",
  });
  assert.match(
    html,
    /<code>\/publications<\/code><\/td><td>创建作品<br><small>带键<\/small><\/td><td>读写<\/td>/,
  );
  assert.match(html, /列出 Webhook<\/td><td>只读<\/td>/);
  assert.throws(
    () => renderReference(zh, labels, operations, { "create-publication": "创建作品" }),
    /no zh summary for list-workspace-webhooks/,
  );
});

test("a page fills its placeholders and names its sections", () => {
  const { meta, markdown } = parsePage(
    "---\ntitle: Webhooks\nnav: Webhooks\ndescription: Events for your server.\n---\n\n# Webhooks\n\n## Check the signature {#signature}\n\nSend to `{{API}}/hooks`.\n\n> **Keep it secret.** Always.\n",
  );
  assert.equal(meta.title, "Webhooks");
  const { html, headings } = renderMarkdown(markdown, { API: "https://api.example" });
  assert.deepEqual(headings, [{ id: "signature", text: "Check the signature" }]);
  assert.match(html, /<h2 id="signature">Check the signature<\/h2>/);
  assert.match(html, /<code>https:\/\/api\.example\/hooks<\/code>/);
  assert.match(html, /<blockquote class="note">/);
});

test("a page with a mistake does not build", () => {
  assert.throws(() => renderMarkdown("Send to {{NOWHERE}}.", {}), /unknown placeholder/);
  assert.throws(() => renderMarkdown("## No anchor\n", {}), /heading without \{#anchor\}/);
  assert.throws(() => parsePage("# No front matter\n"), /front matter/);
  assert.throws(() => parsePage("---\ntitle: Only a title\n---\n"), /front matter needs "nav"/);
});
