// Renames the product in the web app's message catalogs.
//
// PostCC is a modified version of OpenPost. Interface copy names the
// product about 270 times per locale; this script replaces that name in every
// catalog so the fork's name lives in one command instead of hand edits.
//
//   bun scripts/postcc/rename-product.mjs                # OpenPost -> PostCC
//   bun scripts/postcc/rename-product.mjs --to NewName   # after a rename
//   bun scripts/postcc/rename-product.mjs --check        # exit 1 if anything is left
//
// Run it again after merging upstream: new upstream messages arrive naming
// OpenPost. It is safe to repeat. Messages in `keep` state facts about the
// upstream project and are never changed.
import { readdir, readFile, writeFile } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../..");
const catalogs = path.join(root, "apps/web/messages");

// The upstream operator's legal identity. It is true of OpenPost only.
const keep = new Set(["public_home_footer"]);

const args = process.argv.slice(2);
const option = (name, fallback) => {
  const index = args.indexOf(name);
  return index === -1 ? fallback : args[index + 1];
};
const from = option("--from", "OpenPost");
const to = option("--to", "PostCC");
const check = args.includes("--check");
if (!from || !to || !/^[\p{L}\p{N}][\p{L}\p{N} .-]*$/u.test(to)) {
  console.error("Usage: rename-product.mjs [--from Name] [--to Name] [--check]");
  process.exit(2);
}

// Match the product name where it stands alone, so identifiers such as
// @openpost/ui, openpo.st or OpenPostBot stay as they are. The boundary is
// ASCII only: Chinese and Japanese copy writes the name directly against text.
const escaped = from.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
const pattern = new RegExp(`(?<![A-Za-z0-9@/._-])${escaped}(?![A-Za-z0-9])`, "g");

let remaining = 0;
let changed = 0;
for (const file of (await readdir(catalogs)).filter((name) => name.endsWith(".json")).sort()) {
  const target = path.join(catalogs, file);
  const messages = JSON.parse(await readFile(target, "utf8"));
  let fileChanges = 0;
  for (const [key, value] of Object.entries(messages)) {
    if (typeof value !== "string" || keep.has(key)) continue;
    const next = value.replace(pattern, to);
    if (next === value) continue;
    fileChanges += 1;
    if (!check) messages[key] = next;
  }
  if (check) remaining += fileChanges;
  else if (fileChanges > 0) {
    await writeFile(target, `${JSON.stringify(messages, null, "\t")}\n`);
    changed += fileChanges;
  }
}

if (check) {
  if (remaining > 0) {
    console.error(
      `${remaining} messages still name ${from}. Run: bun scripts/postcc/rename-product.mjs`,
    );
    process.exit(1);
  }
  console.log(`No message names ${from}.`);
} else {
  console.log(`Renamed ${from} to ${to} in ${changed} messages.`);
}
