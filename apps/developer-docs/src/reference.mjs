// The endpoint list and the downloadable contract, both taken from the API's
// own OpenAPI document (apps/web/openapi.json) so they cannot drift from it.
import { escapeHTML } from "./layout.mjs";
import { SITE } from "./site.mjs";

const METHODS = ["get", "post", "put", "patch", "delete"];

// Operations that are documented although the automation catalogue does not
// list them for client libraries: the Workspace webhooks.
const ALSO_DOCUMENTED = new Set([
  "list-workspace-webhooks",
  "create-workspace-webhook",
  "list-workspace-webhook-deliveries",
  "test-workspace-webhook",
  "delete-workspace-webhook",
]);

// Sections of the list, in reading order. `tags` are the contract's tags.
const SECTIONS = [
  {
    id: "workspaces",
    tags: ["Workspaces"],
    en: "Workspaces, links and webhooks",
    zh: "工作区、链接和 Webhook",
  },
  {
    id: "accounts",
    tags: ["Accounts", "Provider Readiness", "Social Sets"],
    en: "Accounts",
    zh: "账号",
  },
  { id: "publications", tags: ["Publications", "Posting Schedules"], en: "Posts", zh: "作品" },
  { id: "media", tags: ["Media"], en: "Media", zh: "素材" },
  { id: "jobs", tags: ["Jobs"], en: "Jobs", zh: "任务" },
  {
    id: "results",
    tags: ["Analytics", "Engagement", "Messaging", "Notifications", "Growth"],
    en: "Results and inbox",
    zh: "数据和收件箱",
  },
  {
    id: "writing",
    tags: ["Prompts", "Voice Profiles", "Repost Automation"],
    en: "Writing aids and reposts",
    zh: "写作辅助和转发",
  },
];

/** The operations the documentation covers, with what a reader needs of each. */
export function documentedOperations(contract) {
  const operations = [];
  for (const [path, item] of Object.entries(contract.paths)) {
    for (const method of METHODS) {
      const operation = item[method];
      if (!operation) continue;
      const automation = operation["x-openpost-automation"] ?? {};
      const listed = automation.exposure === "alpha" || automation.exposure === "stable";
      if (!listed && !ALSO_DOCUMENTED.has(operation.operationId)) continue;
      operations.push({
        id: operation.operationId,
        method: method.toUpperCase(),
        path,
        tag: operation.tags?.[0] ?? "",
        summary: operation.summary ?? "",
        write: automation.access === "write",
        key: (operation.parameters ?? []).some((parameter) => parameter.name === "Idempotency-Key"),
      });
    }
  }
  return operations;
}

/**
 * The endpoint tables for one language. `summaries` translates each
 * operation's one-line summary; English uses the contract's own.
 */
export function renderReference(locale, t, operations, summaries) {
  const known = new Set(SECTIONS.flatMap((section) => section.tags));
  const stray = operations.filter((operation) => !known.has(operation.tag));
  if (stray.length > 0) {
    throw new Error(
      `operations without a section: ${stray.map((operation) => operation.id).join(", ")}`,
    );
  }
  const labels = t.reference;
  return SECTIONS.map((section) => {
    const rows = operations
      .filter((operation) => section.tags.includes(operation.tag))
      .toSorted((a, b) => a.path.localeCompare(b.path) || a.method.localeCompare(b.method))
      .map((operation) => {
        const summary = summaries ? summaries[operation.id] : operation.summary;
        if (!summary) throw new Error(`no ${locale.code} summary for ${operation.id}`);
        const access = operation.write ? labels.writeAccess : labels.readAccess;
        return `<tr><td><span class="method">${operation.method}</span><code>${escapeHTML(operation.path)}</code></td><td>${escapeHTML(summary)}${operation.key ? `<br><small>${labels.key}</small>` : ""}</td><td>${access}</td></tr>`;
      });
    if (rows.length === 0) return "";
    return `<h3 id="${section.id}">${section[locale.code]}</h3>
<div class="table-scroll"><table class="endpoints">
<thead><tr><th>${labels.method}</th><th>${labels.does}</th><th>${labels.access}</th></tr></thead>
<tbody>
${rows.join("\n")}
</tbody>
</table></div>`;
  }).join("\n");
}

// Names of the software this service is built from do not belong in what
// PostCC publishes; the product is named in their place.
function rename(text) {
  return text
    .replaceAll("OpenPost Hosted", "PostCC")
    .replaceAll("OpenPost", "PostCC")
    .replaceAll("openpost_session", "session");
}

function deepRename(value) {
  if (typeof value === "string") return rename(value);
  if (Array.isArray(value)) return value.map(deepRename);
  if (value && typeof value === "object") {
    return Object.fromEntries(
      Object.entries(value)
        .filter(([key]) => !key.startsWith("x-"))
        // A fixed value that carries the other name stays a plain string here:
        // the answer still holds it, and the schema stays true without listing it.
        .filter(
          ([key, inner]) =>
            !(
              key === "enum" &&
              Array.isArray(inner) &&
              inner.some((item) => /openpost/i.test(String(item)))
            ),
        )
        .map(([key, inner]) => [key, deepRename(inner)]),
    );
  }
  return value;
}

/** The OpenAPI document of the documented operations only, to download. */
export function buildContract(contract, operations) {
  const wanted = new Set(operations.map((operation) => operation.id));
  const paths = {};
  for (const [path, item] of Object.entries(contract.paths)) {
    const kept = Object.fromEntries(
      Object.entries(item).filter(
        ([method, operation]) => !METHODS.includes(method) || wanted.has(operation.operationId),
      ),
    );
    if (METHODS.some((method) => kept[method])) paths[path] = kept;
  }
  // Keep the schemas those operations reach, directly or through another schema.
  const schemas = {};
  const collect = (value) => {
    if (Array.isArray(value)) return value.forEach(collect);
    if (!value || typeof value !== "object") return;
    for (const [key, inner] of Object.entries(value)) {
      if (
        key === "$ref" &&
        typeof inner === "string" &&
        inner.startsWith("#/components/schemas/")
      ) {
        const name = inner.slice("#/components/schemas/".length);
        if (!(name in schemas)) {
          schemas[name] = contract.components.schemas[name];
          collect(schemas[name]);
        }
      } else collect(inner);
    }
  };
  collect(paths);
  return deepRename({
    openapi: contract.openapi,
    info: {
      title: `${SITE.name} API`,
      version: contract.info.version,
      description: `The ${SITE.name} HTTP API: connected accounts, media, posts, schedules, results and webhooks. Every request follows the token's access level, the Workspace role of the person who made it, and the plan's limits.`,
      contact: { name: `${SITE.name} support`, email: SITE.email, url: SITE.origin },
      termsOfService: `${SITE.home}/terms/`,
    },
    servers: [{ url: SITE.api, description: SITE.name }],
    security: [{ bearerAuth: [] }],
    tags: (contract.tags ?? []).filter((tag) =>
      Object.values(paths).some((item) =>
        METHODS.some((method) => item[method]?.tags?.includes(tag.name)),
      ),
    ),
    paths,
    components: {
      schemas: Object.fromEntries(
        Object.entries(schemas).toSorted(([a], [b]) => a.localeCompare(b)),
      ),
      securitySchemes: {
        bearerAuth: { type: "http", scheme: "bearer", bearerFormat: `${SITE.name} API token` },
      },
    },
  });
}
