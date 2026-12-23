// Builds the PostCC developer documentation into apps/developer-docs/dist as
// plain static files, for docs.getpostcc.com.
//
//   bun apps/developer-docs/build.mjs
//
// Every page is a folder with index.html, English at the root and other
// languages under their prefix, plus 404.html. The output deploys as-is to
// any static host.
import { createHash } from "node:crypto";
import { copyFile, mkdir, readFile, rm, writeFile } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { renderPage } from "./src/layout.mjs";
import { parsePage, renderMarkdown } from "./src/markdown.mjs";
import { buildContract, documentedOperations, renderReference } from "./src/reference.mjs";
import { ZH_SUMMARIES } from "./src/reference-zh.mjs";
import { LOCALES, PAGES, SITE, STRINGS } from "./src/site.mjs";

const root = path.dirname(fileURLToPath(import.meta.url));
const out = path.join(root, "dist");
const repository = path.join(root, "../..");

await rm(out, { recursive: true, force: true });
await mkdir(out, { recursive: true });

// The stylesheet and the script are named by their contents, so a browser
// never pairs an old copy with a newer page.
async function versioned(file) {
  const contents = await readFile(path.join(root, "src", file));
  await writeFile(path.join(out, file), contents);
  return `/${file}?v=${createHash("sha256").update(contents).digest("hex").slice(0, 10)}`;
}
const assets = { style: await versioned("style.css"), script: await versioned("docs.js") };
for (const file of ["symbol.svg", "symbol-dark.svg", "favicon.svg", "app-icon.svg"]) {
  await copyFile(path.join(repository, "assets/brand/postcc", file), path.join(out, file));
}

const contract = JSON.parse(await readFile(path.join(repository, "apps/web/openapi.json"), "utf8"));
const operations = documentedOperations(contract);
await writeFile(
  path.join(out, "openapi.json"),
  `${JSON.stringify(buildContract(contract, operations), null, 2)}\n`,
);

const values = {
  APP: SITE.app,
  API: SITE.api,
  MCP: SITE.mcp,
  DOCS: SITE.origin,
  HOME: SITE.home,
  EMAIL: SITE.email,
};
// Where a page asks for the endpoint tables; the build puts them there.
const ENDPOINTS_MARK = "@@endpoints@@";
const written = [];
const urls = [];
for (const locale of LOCALES) {
  const t = STRINGS[locale.code];
  const base = path.join(out, locale.prefix);
  const sources = [];
  for (const page of PAGES) {
    const file = path.join(root, "content", locale.code, `${page.file}.md`);
    sources.push({ page, ...parsePage(await readFile(file, "utf8")) });
  }
  const nav = sources.map(({ page, meta }) => ({ path: page.path, label: meta.nav }));
  for (const { page, meta, markdown } of sources) {
    const rendered = renderMarkdown(markdown, {
      ...values,
      ENDPOINTS: ENDPOINTS_MARK,
    });
    // The endpoint tables are built from the contract, in place of their marker.
    // A page is written with the English paths; its links lead to the same
    // page in its own language.
    const body = rendered.html
      .replaceAll(/href="(\/[^"#]*)(#[^"]*)?"/g, (whole, target, anchor = "") =>
        PAGES.some((other) => other.path === target)
          ? `href="${locale.prefix}${target}${anchor}"`
          : whole,
      )
      .replace(
        `<p>${ENDPOINTS_MARK}</p>`,
        renderReference(locale, t, operations, locale.code === "zh" ? ZH_SUMMARIES : undefined),
      );
    if (body.includes(ENDPOINTS_MARK)) throw new Error(`${file}: the endpoint list was not placed`);
    if (
      markdown.includes("{{ENDPOINTS}}") &&
      !operations.every((operation) => body.includes(`<code>${operation.path}</code>`))
    ) {
      throw new Error(`${file}: the endpoint list is incomplete`);
    }
    const html = renderPage(locale, t, {
      path: page.path,
      title: meta.title,
      description: meta.description,
      body,
      nav,
      headings: rendered.headings,
      assets,
    });
    const dir = path.join(base, page.path);
    await mkdir(dir, { recursive: true });
    await writeFile(path.join(dir, "index.html"), html);
    written.push({ file: path.join(dir, "index.html"), html });
    urls.push(`${SITE.origin}${locale.prefix}${page.path}`);
  }
  const missing = renderPage(locale, t, {
    path: "/404/",
    title: t.notFoundTitle,
    description: t.notFoundBody,
    body: `<h1>${t.notFoundTitle}</h1>\n<p>${t.notFoundBody} <a href="${locale.prefix}/">${t.notFoundLink}</a></p>`,
    nav,
    headings: [],
    assets,
    noindex: true,
  });
  await writeFile(path.join(base, "404.html"), missing);
  written.push({ file: path.join(base, "404.html"), html: missing });
}

await writeFile(
  path.join(out, "sitemap.xml"),
  `<?xml version="1.0" encoding="UTF-8"?>\n<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">\n${urls.map((url) => `<url><loc>${url}</loc></url>`).join("\n")}\n</urlset>\n`,
);
await writeFile(
  path.join(out, "robots.txt"),
  `User-agent: *\nAllow: /\nSitemap: ${SITE.origin}/sitemap.xml\n`,
);

// What the build must never publish, and links that would lead nowhere.
const problems = [];
const pagePaths = new Set(
  LOCALES.flatMap((locale) => PAGES.map((page) => `${locale.prefix}${page.path}`)),
);
const publishedText = [
  ...written,
  { file: "openapi.json", html: await readFile(path.join(out, "openapi.json"), "utf8") },
];
for (const { file, html } of publishedText) {
  const upstream = /open[\s_-]?post(?!cc)|openpo\.st/i.exec(html);
  if (upstream)
    problems.push(
      `${file}: names the upstream project ("${html.slice(Math.max(0, upstream.index - 40), upstream.index + 40).replaceAll("\n", " ")}")`,
    );
  if (/\{\{[A-Z_]+\}\}|\{#[a-z0-9-]+\}/.test(html) && file !== "openapi.json")
    problems.push(`${file}: an unfilled placeholder or anchor`);
}
for (const { file, html } of written) {
  const ids = new Set([...html.matchAll(/\sid="([^"]+)"/g)].map((match) => match[1]));
  for (const [, href] of html.matchAll(/<a [^>]*href="([^"]+)"/g)) {
    if (href.startsWith("#")) {
      if (!ids.has(href.slice(1))) problems.push(`${file}: no section ${href}`);
      continue;
    }
    if (!href.startsWith("/")) continue;
    const [target, anchor] = href.split("#");
    if (target === "/openapi.json") continue;
    if (!pagePaths.has(target)) {
      problems.push(`${file}: no page ${target}`);
      continue;
    }
    if (anchor) {
      const page = written.find((other) => other.file === path.join(out, target, "index.html"));
      if (!page?.html.includes(` id="${anchor}"`)) problems.push(`${file}: no section ${href}`);
    }
  }
}
if (problems.length > 0) {
  console.error(problems.join("\n"));
  process.exit(1);
}
console.log(
  `developer docs: ${written.length} pages, ${operations.length} operations in ${path.relative(repository, out)}`,
);
