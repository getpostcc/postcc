# PostCC developer documentation

The pages of `docs.getpostcc.com`: the HTTP API, API tokens, webhooks and the MCP server, in English and Chinese. Customer guides and the upstream documentation are not part of it.

## Build

```sh
bun run build:developer-docs
```

The site is written to `apps/developer-docs/dist` as plain static files: every page is a folder with `index.html`, English at the root and Chinese under `/zh`, with `404.html`, `sitemap.xml`, `robots.txt` and `openapi.json`. Deploy that folder as it is to any static host. Nothing in it needs a server, a build step or environment variables.

To look at it locally:

```sh
cd apps/developer-docs/dist && python3 -m http.server 8080
```

## Where things are

| Path                                             | Holds                                                                                      |
| ------------------------------------------------ | ------------------------------------------------------------------------------------------ |
| `content/<language>/<page>.md`                   | A page's text. Front matter needs `title`, `nav` and `description`                         |
| `src/site.mjs`                                   | The site's addresses, the languages, the page order and the interface words                |
| `src/reference.mjs`                              | The endpoint tables and the downloadable contract, both taken from `apps/web/openapi.json` |
| `src/reference-zh.mjs`                           | The Chinese one-line summary of every listed operation                                     |
| `src/layout.mjs`, `src/style.css`, `src/docs.js` | The page frame, its looks, and the copy buttons and phone menu                             |
| `build.mjs`                                      | The build and its checks                                                                   |

## Writing a page

- Write links to other pages with their English path, such as `[Webhooks](/webhooks/)`. The build points them at the page's own language.
- Give every second-level heading an anchor: `## Check the signature {#signature}`. Use the same anchor in every language.
- `{{API}}`, `{{MCP}}`, `{{APP}}`, `{{DOCS}}`, `{{HOME}}` and `{{EMAIL}}` are filled from `src/site.mjs`. `{{ENDPOINTS}}` places the endpoint tables.
- A quote that opens with bold text is shown as a note.
- Name buttons and fields as the app shows them, in the page's language (`apps/web/messages/en.json` and `zh.json`).
- A new page is one line in `PAGES` and one Markdown file per language.

## What the build refuses

- A name of the software PostCC is built from, in a page or in the contract.
- An unknown placeholder, a second-level heading without an anchor, or a link to a page or section that does not exist.
- A listed operation without a Chinese summary, or an endpoint list that misses a listed operation.

## When the API changes

The endpoint tables and `openapi.json` follow `apps/web/openapi.json`, so rebuild after regenerating the contract. An operation appears when the automation catalogue exposes it, or when `ALSO_DOCUMENTED` in `src/reference.mjs` names it. Add its Chinese summary to `src/reference-zh.mjs`; the build stops until it is there.

Examples in the pages are written by hand. Check them against a running instance when the request or the answer of an endpoint changes. The webhook signature samples were run against a real signed request.
