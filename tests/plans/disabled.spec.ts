import { expect, test, type APIRequestContext } from "@playwright/test";

import { execute } from "../app/database";
import { password } from "../app/helpers";
import {
  bearer,
  boundary,
  buyPlan,
  draft,
  mark,
  newPerson,
  ownAddress,
  paddle,
  sentPosts,
  type Person,
} from "./helpers";

test.use({ ignoreHTTPSErrors: true });
// The server looks once a minute, and each test waits for two looks.
test.describe.configure({ timeout: 200_000 });

/** What the back office writes to turn an account off, and on again. */
function setDisabled(person: Person, disabled: boolean) {
  execute(
    `UPDATE users SET ${disabled ? "disabled_at = now(), disabled_reason = 'abuse'" : "disabled_at = NULL, disabled_reason = NULL"} WHERE email = '${person.email}'`,
  );
}

/** What Paddle is going to do with the person's plan by itself. */
async function plannedChange(request: APIRequestContext, person: Person): Promise<string> {
  const state = await (await request.get(`${paddle}/__state`)).json();
  const id = execute(
    `SELECT provider_subscription_id FROM billing_subscriptions WHERE organization_id = '${person.organizationID}'`,
  );
  const subscription = (
    state.subscriptions as { id: string; scheduled_change: { action: string } | null }[]
  ).find((item) => item.id === id);
  expect(subscription, "the subscription at Paddle").toBeTruthy();
  return subscription!.scheduled_change?.action ?? "none";
}

async function letters(request: APIRequestContext, person: Person): Promise<string[]> {
  const mails = await request.get(`${boundary}/__e2e/mails?to=${encodeURIComponent(person.email)}`);
  return ((await mails.json()) as { source: string }[])
    .map((mail) => mail.source.replace(/=\r?\n/gu, ""))
    .filter((source) => /^Subject: .*account is disabled/mu.test(source));
}

const aLook = { timeout: 75_000, intervals: [1_000] };

test("a disabled account pays nothing more, hears so once, and goes on when it is back", async ({
  request,
}) => {
  const person = await newPerson(request, "disabled");
  await buyPlan(request, person);
  const text = `The harbour lights go on at five. ${mark()}`;
  await draft(request, person, text, new Date(Date.now() + 20_000));
  expect(await plannedChange(request, person)).toBe("none");

  setDisabled(person, true);
  const refused = await request.get("/api/v1/workspaces", { headers: bearer(person.token) });
  expect(refused.status()).toBe(401);
  await expect.poll(() => plannedChange(request, person), aLook).toBe("cancel");
  await expect.poll(async () => (await letters(request, person)).length, aLook).toBe(1);
  const [letter] = await letters(request, person);
  expect(letter).toContain("The reason is abuse or spam");
  expect(letter).toContain("Your plan will not renew");
  expect(letter).toContain("support@getpostcc.com");
  expect(await sentPosts(request, text), "its time came while the account was off").toBe(0);

  setDisabled(person, false);
  const signedIn = await request.post("/api/v1/auth/login", {
    headers: ownAddress(),
    data: { email: person.email, password },
  });
  expect(signedIn.ok(), await signedIn.text()).toBe(true);
  await expect.poll(() => plannedChange(request, person), aLook).toBe("none");
  expect(await letters(request, person)).toHaveLength(1);
  expect(await sentPosts(request, text), "nothing goes out by surprise").toBe(0);
});
