import { LOCALES, SITE } from "./site.mjs";

export function escapeHTML(text) {
  return String(text)
    .replaceAll("&", "&amp;")
    .replaceAll("<", "&lt;")
    .replaceAll(">", "&gt;")
    .replaceAll('"', "&quot;");
}

const WORDMARK = `<picture class="symbol"><source srcset="/symbol-dark.svg" media="(prefers-color-scheme: dark)"><img src="/symbol.svg" alt="" width="28" height="28"></picture><span class="wordmark">PostCC</span>`;

// Links to the same page in each language.
function languageLinks(locale, t, path) {
  const links = LOCALES.map((option) =>
    option.code === locale.code
      ? `<span aria-current="true">${option.label}</span>`
      : `<a href="${option.prefix}${path}" lang="${option.htmlLang}" hreflang="${option.htmlLang}">${option.label}</a>`,
  ).join("");
  return `<nav class="languages" aria-label="${t.language}">${links}</nav>`;
}

/**
 * One page of the documentation. `nav` lists every page of this language as
 * { path, label }; `headings` are the page's own sections.
 */
export function renderPage(
  locale,
  t,
  { path, title, description, body, nav, headings, assets, noindex = false },
) {
  const fullTitle =
    path === "/" ? `${SITE.name} ${t.siteTitle}` : `${title} · ${SITE.name} ${t.siteTitle}`;
  const canonical = `${SITE.origin}${locale.prefix}${path}`;
  const alternates = LOCALES.map(
    (option) =>
      `<link rel="alternate" hreflang="${option.htmlLang}" href="${SITE.origin}${option.prefix}${path}">`,
  ).join("\n");
  const links = noindex
    ? '<meta name="robots" content="noindex">'
    : `<link rel="canonical" href="${canonical}">\n${alternates}\n<link rel="alternate" hreflang="x-default" href="${SITE.origin}${path}">`;
  const switchPath = noindex ? "/" : path;
  const pages = nav
    .map(
      (item) =>
        `<li><a href="${locale.prefix}${item.path}"${item.path === path ? ' aria-current="page"' : ""}>${escapeHTML(item.label)}</a></li>`,
    )
    .join("\n");
  const contents =
    headings.length > 1
      ? `<nav class="contents" aria-label="${t.onThisPage}">
<p class="contents-title">${t.onThisPage}</p>
<ul>
${headings.map((heading) => `<li><a href="#${heading.id}">${escapeHTML(heading.text)}</a></li>`).join("\n")}
</ul>
</nav>`
      : "";
  const index = nav.findIndex((item) => item.path === path);
  const previous = index > 0 ? nav[index - 1] : undefined;
  const next = index >= 0 && index < nav.length - 1 ? nav[index + 1] : undefined;
  const pager =
    previous || next
      ? `<nav class="pager" aria-label="${t.pages}">
${previous ? `<a class="pager-previous" href="${locale.prefix}${previous.path}"><span>${t.previous}</span>${escapeHTML(previous.label)}</a>` : "<span></span>"}
${next ? `<a class="pager-next" href="${locale.prefix}${next.path}"><span>${t.next}</span>${escapeHTML(next.label)}</a>` : ""}
</nav>`
      : "";
  return `<!doctype html>
<html lang="${locale.htmlLang}">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>${escapeHTML(fullTitle)}</title>
<meta name="description" content="${escapeHTML(description)}">
${links}
<meta property="og:type" content="website">
<meta property="og:site_name" content="${SITE.name} ${t.siteTitle}">
<meta property="og:title" content="${escapeHTML(fullTitle)}">
<meta property="og:description" content="${escapeHTML(description)}">
<meta property="og:url" content="${canonical}">
<meta name="color-scheme" content="light dark">
<meta name="theme-color" content="#ffffff" media="(prefers-color-scheme: light)">
<meta name="theme-color" content="#0b0d12" media="(prefers-color-scheme: dark)">
<link rel="icon" href="/favicon.svg" type="image/svg+xml">
<link rel="apple-touch-icon" href="/app-icon.svg">
<link rel="stylesheet" href="${assets.style}">
<script src="${assets.script}" defer></script>
</head>
<body data-copy="${t.copy}" data-copied="${t.copied}">
<a class="skip-link" href="#main">${t.skip}</a>
<header class="site-header">
  <div class="header-row">
    <a class="brand" href="${locale.prefix}/">${WORDMARK}<span class="brand-section">${t.siteTitle}</span></a>
    <button class="menu-button" type="button" aria-expanded="false" aria-controls="sidebar">${t.menu}</button>
    ${languageLinks(locale, t, switchPath)}
    <a class="button" href="${SITE.app}">${t.openApp}</a>
  </div>
</header>
<div class="layout">
  <nav class="sidebar" id="sidebar" aria-label="${t.pages}">
    <ul>
${pages}
    </ul>
  </nav>
  <main id="main">
    <article class="prose">
${body}
    </article>
${pager}
  </main>
  <aside class="aside">
${contents}
  </aside>
</div>
<footer class="site-footer">
  <div class="footer-row">
    <nav aria-label="${SITE.name}">
      <a href="${SITE.home}${locale.prefix}/">${t.website}</a>
      <a href="${SITE.home}${locale.prefix}/help/">${t.help}</a>
      <a href="${SITE.home}${locale.prefix}/privacy/">${t.privacy}</a>
      <a href="${SITE.home}${locale.prefix}/terms/">${t.terms}</a>
      <a href="mailto:${SITE.email}">${SITE.email}</a>
    </nav>
    ${languageLinks(locale, t, switchPath)}
  </div>
</footer>
</body>
</html>
`;
}
