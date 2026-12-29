import { execFileSync } from "node:child_process";
import { rmSync } from "node:fs";

import { adminDatabaseURL, e2eDatabaseName, e2ePort } from "./database";

// Playwright's global teardown for the suites that start an OpenPost server.
// Each port has a database and a certificate of its own, so a run on a port
// nobody uses again would leave them behind for good.
export default function dropDatabase(): void {
  if (process.env.OPENPOST_APP_E2E_REUSE_SERVER === "1") return;
  for (const suite of ["app", "plans"])
    for (const type of ["crt", "key"])
      rmSync(`/tmp/openpost-${suite}-e2e-${e2ePort}-mastodon.${type}`, { force: true });
  if (process.env.OPENPOST_APP_E2E_KEEP_DATABASE === "1") return;
  // The server is still connected: Playwright stops it after this.
  const statement = `DROP DATABASE IF EXISTS ${e2eDatabaseName()} WITH (FORCE)`;
  try {
    execFileSync(
      "psql",
      [adminDatabaseURL(), "-X", "-v", "ON_ERROR_STOP=1", "-q", "-c", statement],
      {
        stdio: ["ignore", "ignore", "pipe"],
      },
    );
  } catch {
    // The tests have their result already. The command is not repeated here
    // because its error would print the server's URL.
    console.warn(`Could not drop the test database ${e2eDatabaseName()}.`);
  }
}
