// Lists the server-written text a language still shows in English.
//
//   bun scripts/server-text.mjs zh
//
// It reads the capability catalogue's English text from the server
// (apps/server/cmd/openpost-server-text) and looks each entry up in
// apps/web/src/lib/server-text/<language>.json the way the web app does.
// Validation messages are built at run time and are not listed here; see
// docs/development/server-text.md.
import { readFile } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const locale = process.argv[2];
if (!locale) {
  console.error("Usage: bun scripts/server-text.mjs <language>");
  process.exit(2);
}

const catalogPath = path.join(root, "apps/web/src/lib/server-text", `${locale}.json`);
const catalog = JSON.parse(await readFile(catalogPath, "utf8").catch(() => '{"text":{}}'));
const patterns = (catalog.patterns ?? []).map(([match]) => new RegExp(match));

const child = Bun.spawn(["go", "run", "-tags", "dev", "./cmd/openpost-server-text"], {
  cwd: path.join(root, "apps/server"),
  stdout: "pipe",
  stderr: "inherit",
});
const [status, output] = await Promise.all([child.exited, new Response(child.stdout).text()]);
if (status !== 0) process.exit(status);
const inventory = JSON.parse(output);

// The web app shows a stored option such as followers_only as "Followers only".
function optionText(option) {
  const words = option
    .replace(/([a-z])([A-Z])/g, "$1 $2")
    .replaceAll("_", " ")
    .toLowerCase();
  return words.charAt(0).toUpperCase() + words.slice(1);
}

const translated = (text) => text in catalog.text || patterns.some((pattern) => pattern.test(text));
const groups = [
  ["Setting and format names", inventory.labels],
  ["Option names", inventory.options.map(optionText)],
  ["Help and reasons", inventory.sentences],
];

let missing = 0;
let total = 0;
for (const [title, entries] of groups) {
  const untranslated = [...new Set(entries)].filter((text) => !translated(text));
  total += new Set(entries).size;
  missing += untranslated.length;
  if (untranslated.length === 0) continue;
  console.log(`\n${title} (${untranslated.length})`);
  for (const text of untranslated) console.log(`  ${JSON.stringify(text)}`);
}
console.log(`\n${locale}: ${total - missing} of ${total} translated, ${missing} still in English.`);
