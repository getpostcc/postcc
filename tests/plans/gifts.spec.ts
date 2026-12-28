import { execFileSync } from "node:child_process";
import { fileURLToPath } from "node:url";
import { expect, test } from "@playwright/test";

import {
  bearer,
  draft,
  expectSentOnce,
  mark,
  newPerson,
  REFUSAL,
  standing,
  type Person,
} from "./helpers";
import config from "./playwright.config";

// Our own people and the reviewers of the platforms publish without paying: one
// command gives them a plan and takes it back. plans.spec.ts does the same on
// the Users page.
test.use({ ignoreHTTPSErrors: true });
test.setTimeout(120_000);

const servers = config.webServer;
const server = Array.isArray(servers) ? servers.at(-1)! : servers!;

/** Runs `openpost gift-plan` beside the running server, as on the real one. */
function giftPlan(...words: string[]): string {
  const binary = process.env.OPENPOST_APP_E2E_SERVER_BINARY;
  return execFileSync(
    binary ?? "go",
    [...(binary ? [] : ["run", "-tags", "dev", "./cmd/openpost"]), "gift-plan", ...words],
    {
      cwd: fileURLToPath(new URL("../../apps/server", import.meta.url)),
      env: { ...process.env, ...server.env },
      encoding: "utf8",
    },
  );
}

test("a reviewer's account publishes once a command gave it a plan, until it is taken back", async ({
  request,
}) => {
  const reviewer = await newPerson(request, "reviewer");
  const publish = async (person: Person, text: string) => {
    const post = await draft(request, person, text);
    return request.post(`/api/v1/publications/${post.id}/publish-now`, {
      headers: bearer(person.token),
      data: { expected_revision: post.revision },
    });
  };
  expect((await publish(reviewer, `before the gift ${mark()}`)).status()).toBe(402);

  giftPlan("--email", reviewer.email, "--plan", "team");
  expect(await standing(request, reviewer)).toBe("gift");
  expect(giftPlan("--list")).toContain(reviewer.email);
  const text = `with the gift ${mark()}`;
  expect((await publish(reviewer, text)).ok()).toBe(true);
  await expectSentOnce(request, text);

  giftPlan("--email", reviewer.email, "--remove");
  expect(giftPlan("--list")).not.toContain(reviewer.email);
  const refused = await publish(reviewer, `after the gift ${mark()}`);
  expect(refused.status()).toBe(402);
  expect((await refused.json()).detail).toContain(REFUSAL);
});
