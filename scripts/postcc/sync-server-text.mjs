// Copies the web app's server-text catalogues into the Go server, which
// writes emails in the recipient's language from the same translations.
// The web files are the ones to edit; run this after changing one:
//
//   bun scripts/postcc/sync-server-text.mjs
//
// apps/server/internal/servertext has a test that fails while the copies differ.
import { copyFileSync, readdirSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const root = join(dirname(fileURLToPath(import.meta.url)), "..", "..");
const source = join(root, "apps", "web", "src", "lib", "server-text");
const target = join(root, "apps", "server", "internal", "servertext");

for (const file of readdirSync(source).filter((name) => name.endsWith(".json"))) {
  copyFileSync(join(source, file), join(target, file));
  console.log(`servertext: ${file}`);
}
