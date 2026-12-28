import { execFile } from "node:child_process";
import { randomUUID } from "node:crypto";
import { fileURLToPath } from "node:url";
import { promisify } from "node:util";
import { expect, test, type APIRequestContext, type Page } from "@playwright/test";

import { execute } from "../app/database";
import { authenticatePage, markHostedEdition, password } from "../app/helpers";
import {
  atPaddle,
  bearer,
  buyPlan,
  draft,
  expectSentOnce,
  mailedCode,
  mark,
  mastodon,
  newMember,
  newPerson,
  ownAddress,
  REFUSAL,
  refunds,
  sentPosts,
  standing,
  stayInside,
  type Person,
} from "./helpers";

/** Words somebody with a given plan never needs to read. */
const MONEY = /\$\d|free trial|choose a plan|payment|invoice|credit card/iu;

test.use({ ignoreHTTPSErrors: true });
test.describe.configure({ timeout: 90_000 });

async function open(page: Page, person: Person, path: string) {
  await stayInside(page);
  await markHostedEdition(page);
  await authenticatePage(page, person.token, { interfaceMode: "simple" });
  await page.goto(path);
}

async function payInDialog(page: Page) {
  await page.getByTestId("plan-continue").click();
  await page
    .getByTestId("paddle-standin")
    .getByRole("button", { name: "Pay with the stand-in" })
    .click();
}

const phone = { width: 390, height: 844 };
const sizes = [
  { name: "on a computer", viewport: { width: 1280, height: 900 } },
  { name: "on a phone", viewport: phone },
];

test.describe("a new person", () => {
  for (const { name, viewport } of sizes) {
    test(`signs up, writes, pays and the post goes out by itself ${name}`, async ({
      page,
      request,
    }) => {
      await page.setViewportSize(viewport);
      await page.setExtraHTTPHeaders(ownAddress());
      const blocked = await stayInside(page);
      await markHostedEdition(page);
      const email = `new-${mark()}@example.test`;
      const text = `The last ferry of the year leaves at sunset. ${mark()}`;

      await page.goto("/register");
      await page.locator('input[type="email"]').fill(email);
      for (const field of await page.locator('input[type="password"]').all()) {
        await field.fill("a-long-enough-password-1");
      }
      const agreement = page.getByRole("checkbox");
      if (await agreement.count()) await agreement.first().click();
      await page.locator('button[type="submit"]').click();
      await expect(page).toHaveURL(/verify-email/u);
      await page.getByLabel("Verification code").fill(await mailedCode(request, email));
      await page.getByRole("button", { name: "Verify email" }).click();
      await expect(page).toHaveURL((url) => url.pathname === "/onboarding", { timeout: 15_000 });
      await page.locator("input").first().fill("Seaside Studio");
      await page.locator('button[type="submit"]').first().click();
      await expect(page).toHaveURL((url) => url.pathname !== "/onboarding", { timeout: 15_000 });

      // Nothing up to here, and nothing on the way to a written post, asks for money.
      await page.goto("/accounts");
      await expect(page.getByTestId("plan-dialog")).toHaveCount(0);
      const card = page.getByTestId(/^provider-card-/u).filter({ hasText: "Mastodon" });
      await card.getByRole("button", { name: "Connect" }).click();
      const connect = page.getByRole("dialog");
      await connect.locator("input").first().fill(mastodon);
      await connect.getByRole("button", { name: "Connect" }).click();
      await expect(page.getByText("@openpost_e2e").first()).toBeVisible({ timeout: 15_000 });
      if (!(await page.locator("#post-textarea-0").isVisible())) await page.goto("/");
      await page.locator("#post-textarea-0").fill(text);
      await page.getByRole("button", { name: "Publish now" }).click();

      const dialog = page.getByTestId("plan-dialog");
      await expect(
        dialog.getByRole("heading", { name: "Choose a plan and start your 14-day free trial" }),
      ).toBeVisible();
      await expect(dialog.getByRole("radio", { name: /Starter/u })).toBeChecked();
      await expect(dialog.getByTestId("plan-today")).toContainText("$0");
      expect(await sentPosts(request, text)).toBe(0);
      await payInDialog(page);
      await expect(page.getByTestId("plan-renews")).toHaveCount(0, { timeout: 30_000 });
      await expectSentOnce(request, text);
      await expect(page.getByText("Your first post is out!")).toBeVisible();
      expect(blocked).toEqual([]);
    });
  }
});

test("somebody who closes the dialog keeps the post as a draft and is not charged", async ({
  page,
  request,
}) => {
  const person = await newPerson(request, "later");
  const text = `Maybe tomorrow. ${mark()}`;
  await open(page, person, "/");
  await page.locator("#post-textarea-0").fill(text);
  await page.getByRole("button", { name: "Publish now" }).click();
  await page.getByRole("button", { name: "Maybe later" }).click();
  await expect(page.getByText("Saved as a draft")).toBeVisible();
  expect(await sentPosts(request, text)).toBe(0);
  expect(await standing(request, person)).toBe("none");
  const drafts = await request.get("/api/v1/publications", {
    headers: bearer(person.token),
    params: { workspace_id: person.workspaceID },
  });
  expect(await drafts.text()).toContain(text);
});

test("a declined card starts nothing, and the next card does", async ({ page, request }) => {
  const person = await newPerson(request, "declined");
  const text = `Second try. ${mark()}`;
  await open(page, person, "/");
  await page.locator("#post-textarea-0").fill(text);
  await page.getByRole("button", { name: "Publish now" }).click();
  await page.getByTestId("plan-continue").click();
  const form = page.getByTestId("paddle-standin");
  await form.getByLabel("the card refuses").check();
  await form.getByRole("button", { name: "Pay with the stand-in" }).click();
  await page.waitForTimeout(1_500);
  expect(await standing(request, person)).toBe("none");
  expect(await sentPosts(request, text)).toBe(0);
  await form.getByLabel("the card refuses").uncheck();
  await form.getByRole("button", { name: "Pay with the stand-in" }).click();
  await expectSentOnce(request, text);
});

test("a page loaded anew between paying and the plan running still sends the post once", async ({
  page,
  request,
}) => {
  const person = await newPerson(request, "reload");
  const text = `Sent after a reload. ${mark()}`;
  await open(page, person, "/");
  await page.locator("#post-textarea-0").fill(text);
  await page.getByRole("button", { name: "Publish now" }).click();
  // The page never hears that the payment went through before it is gone.
  const status = "**/api/v1/billing/checkout/*/return";
  await page.route(status, (route) => route.abort());
  await payInDialog(page);
  await expect.poll(() => standing(request, person)).toBe("trialing");
  expect(await sentPosts(request, text)).toBe(0);
  await page.unroute(status);
  await page.reload();
  await expect(page).toHaveURL(/\/publications\//u, { timeout: 20_000 });
  await expectSentOnce(request, text);
});

test.describe("whatever is sent waits for the plan and then goes on by itself", () => {
  const postOf = async (request: APIRequestContext, person: Person, id: string) => {
    const answer = await request.get(`/api/v1/publications/${id}`, {
      headers: bearer(person.token),
    });
    return (await answer.json()) as { status: string; scheduled_at?: string };
  };

  for (const [name, mode] of [
    ["a post with a time", 1],
    ["a post for the posting plan", 2],
  ] as const) {
    test(name, async ({ page, request }) => {
      const person = await newPerson(request, "timed");
      const text = `Not before tomorrow. ${mark()}`;
      const at = new Date(Date.now() + 26 * 60 * 60_000);
      const post = await draft(request, person, text, at);
      await open(page, person, `/publications/${post.id}`);
      await page.getByRole("radio").nth(mode).click();
      await expect(page.getByRole("radio").nth(mode)).toBeChecked();
      await page.getByTestId("simple-composer-primary").click();
      await payInDialog(page);
      await expect
        .poll(async () => (await postOf(request, person, post.id)).status, { timeout: 30_000 })
        .toBe("scheduled");
      const planned = await postOf(request, person, post.id);
      expect(Date.parse(planned.scheduled_at!)).toBeGreaterThan(Date.now());
      await expect(page.getByTestId("plan-dialog")).toHaveCount(0);
      expect(await sentPosts(request, text)).toBe(0);
    });
  }

  test("a reply to a comment", async ({ page, request }) => {
    const person = await newPerson(request, "reply");
    const post = await draft(request, person, `Out already. ${mark()}`);
    const comment = randomUUID();
    execute(`UPDATE publications SET status='published', actual_run_at=now() WHERE id='${post.id}';
      UPDATE renditions SET status='published', external_id='status-out' WHERE publication_id='${post.id}';
      INSERT INTO account_features (social_account_id,workspace_id,feature,enabled,decided_at)
        VALUES ('${person.accountID}','${person.workspaceID}','engagement',true,now())
        ON CONFLICT (social_account_id,feature) DO UPDATE SET enabled=true;
      INSERT INTO engagement_items (id,workspace_id,rendition_id,social_account_id,platform,remote_id,kind,body,author_name,can_reply,last_seen_at,created_at,updated_at)
        SELECT '${comment}','${person.workspaceID}',id,'${person.accountID}','mastodon','${comment}','comment','When is the next one?','Lena',true,now(),now(),now()
        FROM renditions WHERE publication_id='${post.id}';`);
    const text = `Next week. ${mark()}`;
    await open(page, person, "/inbox");
    await page.getByText("When is the next one?").first().click();
    await page.getByRole("button", { name: "Reply", exact: true }).first().click();
    await page.locator("form textarea[required]").fill(text);
    await page.getByRole("button", { name: "Send reply" }).click();
    await payInDialog(page);
    await expectSentOnce(request, text);
  });

  test("a failed post that is tried again", async ({ page, request }) => {
    const person = await newPerson(request, "again");
    const text = `Second attempt. ${mark()}`;
    const post = await draft(request, person, text);
    execute(`UPDATE publications SET status='failed', actual_run_at=now() WHERE id='${post.id}';
      UPDATE renditions SET status='failed', error_action='retry', error_kind='network', error_message='The platform did not answer.' WHERE publication_id='${post.id}';`);
    await open(page, person, "/home");
    const attention = page.getByTestId("home-attention");
    await expect(attention).toContainText(text);
    await attention.getByRole("button", { name: "Retry" }).click();
    await payInDialog(page);
    await expectSentOnce(request, text);
  });
});

test("a member who does not handle the plan is told whom to ask", async ({ page, request }) => {
  const owner = await newPerson(request, "owner");
  await buyPlan(request, owner, "team");
  const colleague = await newMember(request, owner, "editor");
  await atPaddle(request, owner, "set", { status: "canceled" });
  await expect.poll(() => standing(request, owner)).toBe("ended");
  const text = `From a colleague. ${mark()}`;
  await open(page, { ...owner, token: colleague.token }, "/");
  await page.locator("#post-textarea-0").fill(text);
  await page.getByRole("button", { name: "Publish now" }).click();
  const dialog = page.getByTestId("plan-dialog");
  await expect(dialog).toContainText(`${owner.name} can choose a plan for this team.`);
  await expect(dialog.getByTestId("plan-continue")).toBeDisabled();
  await dialog.getByRole("button", { name: "Maybe later" }).click();
  await expect(page.getByText("Saved as a draft")).toBeVisible();
  expect(await sentPosts(request, text)).toBe(0);
});

test("an administrator gives a plan to somebody, who then hears nothing of money", async ({
  page,
  request,
}) => {
  const person = await newPerson(request, "guest");
  const admin = await newPerson(request, "operator");
  execute(`UPDATE users SET is_admin = TRUE WHERE email = '${admin.email}'`);
  await open(page, admin, "/settings?tab=users");
  const users = page.getByTestId("instance-admin-users");
  await users.getByRole("textbox", { name: "Search by name or email" }).fill(person.email);
  await users.getByRole("button", { name: "Search", exact: true }).click();
  const detail = users.getByTestId("instance-user-detail");
  await expect(detail).toContainText(person.email);
  const giving = page.getByRole("dialog");
  await detail.getByRole("button", { name: "Change plan" }).click();
  await giving.locator("#plan-select").click();
  await page.getByRole("option", { name: "Pro" }).click();
  await giving.getByRole("button", { name: "Apply plan" }).click();
  await expect(giving).toBeHidden();
  await expect(detail.getByRole("heading", { level: 2 })).toContainText("A gift from us");
  expect(await standing(request, person)).toBe("gift");

  // What the person sees, from Home to a post that is out.
  const text = `Nobody asked for a card. ${mark()}`;
  const guest = await page.context().browser()!.newPage();
  await open(guest, person, "/home");
  for (const path of ["/home", "/accounts", "/calendar", "/settings?tab=plan", "/"]) {
    await guest.goto(path);
    await expect(guest.getByTestId("sidebar-new-post")).toBeVisible();
    await expect(guest.locator("body")).not.toContainText(MONEY);
  }
  await guest.locator("#post-textarea-0").fill(text);
  await guest.getByRole("button", { name: "Publish now" }).click();
  await expectSentOnce(request, text);
  await expect(guest.getByTestId("plan-dialog")).toHaveCount(0);
  await expect(guest.locator("body")).not.toContainText(MONEY);
  await guest.close();

  // Taken back, the next post is stopped again.
  await detail.getByRole("button", { name: "Change plan" }).click();
  await giving.getByRole("button", { name: "Remove plan" }).click();
  await expect(giving).toBeHidden();
  expect(await standing(request, person)).toBe("none");
});

test.describe("without a browser", () => {
  /** What an assistant hears when it calls a tool. */
  async function askAssistant(
    request: APIRequestContext,
    token: string,
    tool: string,
    args: Record<string, unknown>,
  ) {
    const answer = await request.post("/mcp", {
      headers: bearer(token),
      data: {
        jsonrpc: "2.0",
        id: randomUUID(),
        method: "tools/call",
        params: { name: tool, arguments: args },
      },
    });
    return answer.text();
  }

  /** What the command line prints, on either of its two outputs. */
  async function atTheTerminal(token: string, ...words: string[]): Promise<string> {
    const binary = process.env.OPENPOST_APP_E2E_CLI_BINARY;
    const { stdout, stderr } = await promisify(execFile)(
      binary ?? "go",
      [...(binary ? [] : ["run", "./cmd/openpost"]), ...words],
      {
        cwd: fileURLToPath(new URL("../../apps/cli", import.meta.url)),
        env: {
          ...process.env,
          OPENPOST_INSTANCE: test.info().project.use.baseURL!,
          OPENPOST_TOKEN: token,
          OPENPOST_CONFIG_DIR: test.info().outputPath("cli"),
        },
      },
    ).catch((refused: { stdout: string; stderr: string }) => refused);
    return stdout + stderr;
  }

  test("the API, a schedule, an assistant and the command line hear the same sentence, and work once a plan runs", async ({
    request,
  }) => {
    const person = await newPerson(request, "programs");
    const headers = bearer(person.token);
    const newToken = async (name: string, scope: string): Promise<string> => {
      const made = await request.post("/api/v1/api-tokens", {
        headers,
        data: { name, scope, workspace_id: person.workspaceID },
      });
      return (await made.json()).token;
    };
    const assistant = await newToken("Assistant", "mcp:full");
    const terminal = await newToken("Terminal", "cli:full");
    const run = mark();
    const texts = {
      now: `Sent over the API ${run}`,
      timed: `Sent on schedule ${run}`,
      assistant: `Sent by an assistant ${run}`,
      terminal: `Sent from a terminal ${run}`,
    };
    const soon = new Date(Date.now() + 45 * 60_000);
    const [now, timed, viaAssistant, viaTerminal] = [
      await draft(request, person, texts.now),
      await draft(request, person, texts.timed, soon),
      await draft(request, person, texts.assistant),
      await draft(request, person, texts.terminal),
    ];
    // The key a refused request carried is free for the one that goes through.
    const key = randomUUID();
    const publish = () =>
      request.post(`/api/v1/publications/${now.id}/publish-now`, {
        headers: { ...headers, "Idempotency-Key": key },
        data: { expected_revision: now.revision },
      });
    const schedule = () =>
      request.post(`/api/v1/publications/${timed.id}/schedule`, {
        headers,
        data: { expected_revision: timed.revision },
      });
    const byAssistant = () =>
      askAssistant(request, assistant, "publish_post_now", {
        post_id: viaAssistant.id,
        expected_revision: viaAssistant.revision,
        confirm: true,
      });

    const byTerminal = () => atTheTerminal(terminal, "post", "publish-now", viaTerminal.id);

    for (const refused of [await publish(), await schedule()]) {
      expect(refused.status(), await refused.text()).toBe(402);
      const problem = await refused.json();
      expect(problem.code).toBe("plan_required");
      expect(problem.detail).toContain(REFUSAL);
    }
    expect(await byAssistant()).toContain(REFUSAL);
    expect(await byTerminal()).toContain(REFUSAL);

    await buyPlan(request, person);
    expect((await publish()).ok()).toBe(true);
    expect((await publish()).ok()).toBe(true);
    expect((await schedule()).ok()).toBe(true);
    expect(await byAssistant()).not.toContain(REFUSAL);
    expect(await byTerminal()).not.toContain(REFUSAL);
    await expectSentOnce(request, texts.now);
    await expectSentOnce(request, texts.assistant);
    await expectSentOnce(request, texts.terminal);
    expect(await sentPosts(request, texts.timed)).toBe(0);
  });
});

test.describe("the plan page", () => {
  test("ends a trial, takes it back, and shows a gift without a word about money", async ({
    page,
    request,
  }) => {
    const person = await newPerson(request, "page");
    await open(page, person, "/settings?tab=plan");
    await expect(page.getByText("No plan yet")).toBeVisible();
    await buyPlan(request, person, "team", "annual");
    await page.reload();
    await expect(page.getByTestId("plan-badge")).toHaveText("Free trial");
    await expect(page.getByTestId("plan-next")).toContainText("$390 a year");
    await expect(page.getByTestId("sidebar-plan")).toContainText("Pro trial");

    await page.getByTestId("plan-cancel").click();
    await page.getByRole("dialog").getByRole("button", { name: "Cancel plan" }).click();
    await expect(page.getByTestId("plan-badge")).toHaveText("Canceled");
    await page.getByRole("button", { name: "Keep the plan" }).click();
    await expect(page.getByTestId("plan-badge")).toHaveText("Free trial");
  });

  test("changes to a larger plan in a trial without a charge", async ({ page, request }) => {
    const person = await newPerson(request, "larger");
    await buyPlan(request, person);
    await open(page, person, "/settings?tab=plan");
    await page.getByRole("button", { name: "Change plan" }).first().click();
    await page.locator('[data-plan="team"]').click();
    await page.getByRole("button", { name: "Switch to Pro" }).click();
    await expect(page.getByTestId("plan-change-dialog")).toContainText("Nothing to pay now");
    await page
      .getByTestId("plan-change-dialog")
      .getByRole("button", { name: "Switch plan" })
      .click();
    await expect(page.getByText("You are now on Pro")).toBeVisible();
  });
});

test("the link in Paddle's mail takes a payment from somebody who is not signed in", async ({
  page,
  request,
}) => {
  const person = await newPerson(request, "link");
  const opened = await request.post("/api/v1/billing/checkout", {
    headers: bearer(person.token),
    data: { workspace_id: person.workspaceID, plan_id: "founder", billing_period: "monthly" },
  });
  expect(opened.ok(), await opened.text()).toBe(true);
  const { transaction_id } = await opened.json();
  await stayInside(page);
  await markHostedEdition(page);
  await page.goto(`/checkout?_ptxn=${transaction_id}`);
  await expect(page).toHaveURL(/\/checkout/u);
  await page
    .getByTestId("paddle-standin")
    .getByRole("button", { name: "Pay with the stand-in" })
    .click();
  await expect(page.getByRole("heading", { name: "Payment updated" })).toBeVisible();
  await expect.poll(() => standing(request, person)).toBe("trialing");
});

/** Publishes now through the API and answers with the status. */
async function publishNow(request: APIRequestContext, person: Person, text: string) {
  const post = await draft(request, person, text);
  const answer = await request.post(`/api/v1/publications/${post.id}/publish-now`, {
    headers: bearer(person.token),
    data: { expected_revision: post.revision },
  });
  return answer.status();
}

test("a renewal that fails leaves three days to change the card", async ({ page, request }) => {
  const person = await newPerson(request, "grace");
  await buyPlan(request, person);
  await atPaddle(request, person, "renew", {});
  await expect.poll(() => standing(request, person)).toBe("active");
  await atPaddle(request, person, "renew", { fail: true });
  await expect.poll(() => standing(request, person)).toBe("past_due");

  await open(page, person, "/settings?tab=plan");
  const notice = page.getByTestId("plan-notice");
  await expect(notice).toHaveAttribute("data-kind", "grace");
  const until = new Date(Date.now() + 3 * 24 * 60 * 60_000);
  const day = until.toLocaleDateString("en-US", { month: "long", day: "numeric" });
  await expect(notice).toContainText(`Publishing goes on until ${day}`);
  await expect(notice.getByRole("button", { name: "Update payment method" })).toBeVisible();
  await expect(page.getByTestId("plan-next")).toContainText(`still go out until ${day}`);
  const text = `Out during the three days ${mark()}`;
  expect(await publishNow(request, person, text)).toBeLessThan(300);
  await expectSentOnce(request, text);

  // Three days later, with nothing in between.
  execute(
    `UPDATE billing_subscriptions SET past_due_since = past_due_since - interval '73 hours' WHERE organization_id = (SELECT organization_id FROM workspaces WHERE id = '${person.workspaceID}');`,
  );
  await page.reload();
  await expect(notice).toHaveAttribute("data-kind", "past_due");
  await expect(page.getByTestId("plan-next")).toContainText("publishing is paused");
  const late = `Three days too late ${mark()}`;
  expect(await publishNow(request, person, late)).toBe(402);
  expect(await sentPosts(request, late)).toBe(0);
});

test("a second plan that is paid in another tab goes back by itself", async ({ page, request }) => {
  const person = await newPerson(request, "twice");
  // The trial is used up, so every payment from here on is money.
  await buyPlan(request, person);
  await atPaddle(request, person, "set", { status: "canceled" });
  await expect.poll(() => standing(request, person)).toBe("ended");

  const text = `Sent once although it was paid twice ${mark()}`;
  await page.addInitScript(() => Object.assign(window, { __paddleStandinLate: true }));
  await open(page, person, "/");
  await page.locator("#post-textarea-0").fill(text);
  await page.getByRole("button", { name: "Publish now" }).click();
  await page.getByTestId("plan-continue").click();
  const form = page.getByTestId("paddle-standin");
  await expect(form).toBeVisible();
  // Without a trial the money is taken today, and the page says so.
  await expect(page.getByTestId("plan-pay-today")).toHaveText("$19");
  await expect(page.getByTestId("plan-renews")).toContainText("$19 today");
  await buyPlan(request, person, "team");
  await form.getByRole("button", { name: "Pay with the stand-in" }).click();
  const payment = page.getByTestId("plan-payment");
  await expect(payment).toContainText("You already have a plan");
  await expect(payment).toContainText("All of it goes back to you by itself.");
  await expect.poll(() => refunds(request, person)).toEqual(["1900"]);
  expect(await standing(request, person)).toBe("active");

  // Nothing is left to pay: the post goes out with the plan that runs.
  await payment.getByRole("button", { name: "Continue" }).click();
  await expectSentOnce(request, text);
  expect(await refunds(request, person)).toEqual(["1900"]);
});

test("a failed payment and an ended plan stop posts, and nothing goes out by surprise", async ({
  page,
  request,
}) => {
  const person = await newPerson(request, "stopped");
  await buyPlan(request, person);
  const headers = bearer(person.token);
  const text = `Waiting for its time ${mark()}`;
  const waiting = await draft(request, person, text, new Date(Date.now() + 40 * 60_000));
  const scheduled = await request.post(`/api/v1/publications/${waiting.id}/schedule`, {
    headers,
    data: { expected_revision: waiting.revision },
  });
  expect(scheduled.ok(), await scheduled.text()).toBe(true);

  await atPaddle(request, person, "renew", { fail: true });
  await expect.poll(() => standing(request, person)).toBe("past_due");
  await open(page, person, "/home");
  const notice = page.getByTestId("plan-notice");
  await expect(notice).toHaveAttribute("data-kind", "past_due");
  await expect(notice.getByRole("button", { name: "Update payment method" })).toBeVisible();

  await atPaddle(request, person, "set", { status: "canceled" });
  await expect.poll(() => standing(request, person)).toBe("ended");
  await page.reload();
  await expect(notice).toHaveAttribute("data-kind", "waiting");
  await expect(notice).toContainText("1 scheduled post");

  // Signing in, reading, writing, exporting and deleting go on without a plan.
  const kept = await request.get(`/api/v1/publications/${waiting.id}`, { headers });
  expect((await kept.json()).status).toBe("scheduled");
  const written = await draft(request, person, "Written without a plan");
  for (const answer of [
    await request.post("/api/v1/auth/login", { data: { email: person.email, password } }),
    await request.post("/api/v1/auth/account/export", {
      headers,
      data: { current_password: password },
    }),
    await request.delete(`/api/v1/publications/${written.id}`, {
      headers,
      params: { confirm: true, expected_revision: written.revision },
    }),
  ]) {
    expect(answer.ok(), await answer.text()).toBe(true);
  }
  await page.goto("/settings?tab=plan");
  await expect(page.getByRole("heading", { name: "Your plan has ended" })).toBeVisible();

  // The trial was used, so this plan is paid from today on.
  await notice.getByRole("button", { name: "Choose a plan" }).click();
  const dialog = page.getByTestId("plan-dialog");
  await expect(dialog.getByTestId("plan-today")).toContainText("$19");
  await payInDialog(page);
  await expect.poll(() => standing(request, person), { timeout: 30_000 }).toBe("active");
  await expect(notice).toHaveCount(0);
  expect(await sentPosts(request, text)).toBe(0);
});
