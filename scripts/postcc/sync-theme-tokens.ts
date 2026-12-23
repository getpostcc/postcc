// Rewrites the default theme's values in packages/ui/src/lib/tokens.css.
//
// tokens.css carries the default built-in theme as plain CSS variables, for
// pages that render before the theme runtime (and for the static recovery,
// offline and MCP pages, which copy it). Run this after changing the default
// style or colour in packages/ui/src/lib/themes/builtins/, then sync the
// static copies:
//
//   bun scripts/postcc/sync-theme-tokens.ts            # rewrite tokens.css
//   bun scripts/postcc/sync-theme-tokens.ts --check    # exit 1 if it is stale
//   bun scripts/sync-static-ui.mjs
//
// Only variables the theme runtime owns are touched; every other line in the
// file stays as written.
import { readFile, writeFile } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";

import type { ThemeScheme } from "../../packages/ui/src/lib/themes/contracts";
import { resolveDefaultTheme } from "../../packages/ui/src/lib/themes/default-theme";
import { themeSchemeToCssVariables } from "../../packages/ui/src/lib/themes/runtime";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../..");
const tokensPath = path.join(root, "packages/ui/src/lib/tokens.css");
const check = process.argv.includes("--check");

// The dither mask is a data URL the runtime injects; tokens.css never carries it.
const skipped = new Set(["--theme-dither-mask"]);
const blocks: readonly { scheme: ThemeScheme; opening: string }[] = [
  { scheme: "light", opening: ":root {" },
  { scheme: "dark", opening: ".dark {" },
];

const normalize = (value: string) => value.replace(/\s+/g, " ").trim();

function rewriteBlock(source: string, opening: string, scheme: ThemeScheme) {
  const start = source.indexOf(`${opening}\n`);
  if (start === -1) throw new Error(`tokens.css has no "${opening}" block`);
  const end = source.indexOf("\n}\n", start);
  if (end === -1) throw new Error(`tokens.css "${opening}" block is not closed`);

  const variables = new Map(Object.entries(themeSchemeToCssVariables(resolveDefaultTheme(scheme))));
  const changed: string[] = [];
  const body = source
    .slice(start, end)
    .replace(/(--[\w-]+):\s*([^;]+);/g, (declaration, name: string, value: string) => {
      const next = variables.get(name);
      if (next === undefined || skipped.has(name) || normalize(next) === normalize(value)) {
        return declaration;
      }
      changed.push(name);
      return `${name}: ${next};`;
    });
  return { source: source.slice(0, start) + body + source.slice(end), changed };
}

let source = await readFile(tokensPath, "utf8");
const changed: string[] = [];
for (const { scheme, opening } of blocks) {
  const result = rewriteBlock(source, opening, scheme);
  source = result.source;
  changed.push(...result.changed.map((name) => `${scheme} ${name}`));
}

if (changed.length === 0) {
  console.log("tokens.css matches the default theme.");
} else if (check) {
  console.error(`tokens.css is stale for ${changed.length} variables:\n  ${changed.join("\n  ")}`);
  process.exit(1);
} else {
  await writeFile(tokensPath, source);
  console.log(`Rewrote ${changed.length} variables in tokens.css. Format it with oxfmt.`);
}
