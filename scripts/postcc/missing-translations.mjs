// Writes docs/postcc/missing-translations.json: every text of the web app that a
// language it is offered in does not have yet, with the English and the Chinese
// text. Until then the app shows the English one. Run it again after the texts
// changed:
//
//   bun scripts/postcc/missing-translations.mjs
import { writeFile } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { readCatalogs } from "../translation-coverage.mjs";

const root = fileURLToPath(new URL("../..", import.meta.url));
const { catalogs } = await readCatalogs(root);
const english = catalogs.get("en");
const chinese = catalogs.get("zh");
const languages = [...catalogs.keys()].filter((locale) => locale !== "en" && locale !== "zh");

const texts = {};
const count = Object.fromEntries(languages.map((language) => [language, 0]));
for (const [key, en] of Object.entries(english)) {
  const missing = languages.filter((language) => !(key in catalogs.get(language)));
  if (missing.length === 0) continue;
  for (const language of missing) count[language] += 1;
  // Most texts are missing everywhere; the others name the languages.
  texts[key] = { en, zh: chinese[key], ...(missing.length < languages.length && { missing }) };
}

const file = path.join(root, "docs/postcc/missing-translations.json");
await writeFile(file, `${JSON.stringify({ count, texts }, null, 2)}\n`);
console.log(`${Object.keys(texts).length} texts`, count);
