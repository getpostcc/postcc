import { expect, type APIRequestContext, type Page } from "@playwright/test";

import { createPublication, createWorkspace, password } from "../app/helpers";
import { ports } from "./playwright.config";

export const boundary = `http://127.0.0.1:${ports.boundary}`;
export const paddle = `http://127.0.0.1:${ports.paddle}`;
export const mastodon = `https://127.0.0.1:${ports.mastodon}`;
export const REFUSAL = "Choose a plan to publish, schedule or reply. Nothing was sent.";

/** Letters only: the mail catcher takes six digits for a code, in an address too. */
export const mark = () =>
  Array.from({ length: 10 }, () => String.fromCharCode(97 + Math.floor(Math.random() * 26))).join(
    "",
  );

export const bearer = (token: string) => ({ Authorization: `Bearer ${token}` });

export interface Person {
  email: string;
  /** The name others see. */
  name: string;
  token: string;
  workspaceID: string;
  organizationID: string;
  accountID: string;
}

/** The code of the last sign-up mail to an address. */
export async function mailedCode(request: APIRequestContext, email: string): Promise<string> {
  let code = "";
  await expect
    .poll(async () => {
      const answer = await request.get(
        `${boundary}/__e2e/email-code?email=${encodeURIComponent(email)}`,
      );
      code = answer.ok() ? (await answer.json()).code : "";
      return code;
    })
    .toMatch(/^\d{6}$/u);
  return code;
}

export async function mailSubjects(request: APIRequestContext, email: string): Promise<string[]> {
  const mails = await request.get(`${boundary}/__e2e/mails?to=${encodeURIComponent(email)}`);
  return ((await mails.json()) as { source: string }[]).map(
    (mail) => /^Subject: (.*)$/mu.exec(mail.source)?.[1] ?? "",
  );
}

/** How often a text arrived at the social platform. */
export async function sentPosts(request: APIRequestContext, text: string): Promise<number> {
  const statuses = await (await request.get(`${boundary}/__e2e/statuses`)).json();
  return (statuses as { body: string }[]).filter((status) => {
    const body = status.body.trimStart().startsWith("{")
      ? String(JSON.parse(status.body).status)
      : (new URLSearchParams(status.body).get("status") ?? "");
    return body === text;
  }).length;
}

/** Waits until a text went out, and then long enough to see a second one. */
export async function expectSentOnce(request: APIRequestContext, text: string) {
  await expect.poll(() => sentPosts(request, text), { timeout: 30_000 }).toBe(1);
  await new Promise((resolve) => setTimeout(resolve, 3_000));
  expect(await sentPosts(request, text)).toBe(1);
}

/** Sign-ups are limited by address on the network, so every test has its own. */
export function ownAddress() {
  const random = () => 1 + Math.floor(Math.random() * 253);
  return { "X-Forwarded-For": `198.18.${random()}.${random()}` };
}

async function signUp(request: APIRequestContext, name: string) {
  const email = `${name}-${mark()}@example.test`;
  const username = `p-${mark()}`;
  const registered = await request.post("/api/v1/auth/register", {
    headers: ownAddress(),
    data: { email, username, password },
  });
  expect(registered.ok(), await registered.text()).toBe(true);
  const { email_verification_id: challenge_id } = await registered.json();
  const confirmed = await request.post("/api/v1/auth/email-verification/confirm", {
    data: { challenge_id, code: await mailedCode(request, email) },
  });
  expect(confirmed.ok(), await confirmed.text()).toBe(true);
  return { email, username, token: (await confirmed.json()).token as string };
}

/** Somebody else on the person's team. */
export async function newMember(request: APIRequestContext, owner: Person, role: string) {
  const member = await signUp(request, "colleague");
  const invited = await request.post(`/api/v1/workspaces/${owner.workspaceID}/invitations`, {
    headers: bearer(owner.token),
    data: { email: member.email, role },
  });
  expect(invited.ok(), await invited.text()).toBe(true);
  const token = new URL((await invited.json()).accept_url).searchParams.get("token");
  const accepted = await request.post("/api/v1/workspace-invitations/accept", {
    headers: bearer(member.token),
    data: { token },
  });
  expect(accepted.ok(), await accepted.text()).toBe(true);
  return member;
}

/** A person with a confirmed address, a workspace and a connected account. */
export async function newPerson(request: APIRequestContext, name: string): Promise<Person> {
  const { email, username, token } = await signUp(request, name);
  const workspace = await createWorkspace(request, token, "Seaside Studio");
  return {
    email,
    name: username,
    token,
    workspaceID: workspace.id,
    organizationID: workspace.organization_id,
    accountID: await connectMastodon(request, token, workspace.id),
  };
}

async function connectMastodon(request: APIRequestContext, token: string, workspaceID: string) {
  const start = await request.get("/api/v1/accounts/mastodon/auth-url", {
    headers: bearer(token),
    params: { workspace_id: workspaceID, server_name: "Seaside" },
  });
  expect(start.ok(), await start.text()).toBe(true);
  // The platform approves at once and sends the browser back with a code.
  const back = await request.get((await start.json()).url, {
    headers: { ...bearer(token), Cookie: `openpost_session=${token}` },
  });
  expect(back.ok(), await back.text()).toBe(true);
  const accounts = await request.get("/api/v1/accounts", {
    headers: bearer(token),
    params: { workspace_id: workspaceID },
  });
  const [account] = await accounts.json();
  expect(account, "the connected account").toBeTruthy();
  return account.id as string;
}

/** A saved post for the person's account. */
export async function draft(request: APIRequestContext, person: Person, text: string, at?: Date) {
  return createPublication(request, person.token, person.workspaceID, text, {
    social_account_ids: [person.accountID],
    ...(at ? { scheduled_at: at.toISOString() } : {}),
  } as Parameters<typeof createPublication>[4]);
}

/** Buys a plan without a browser: the order is opened here and paid at the stand-in. */
export async function buyPlan(
  request: APIRequestContext,
  person: Person,
  plan: "founder" | "team" | "agency" = "founder",
  period: "monthly" | "annual" = "monthly",
) {
  const opened = await request.post("/api/v1/billing/checkout", {
    headers: bearer(person.token),
    data: { workspace_id: person.workspaceID, plan_id: plan, billing_period: period },
  });
  expect(opened.ok(), await opened.text()).toBe(true);
  const { transaction_id } = await opened.json();
  const paid = await request.post(`${paddle}/__pay`, {
    data: { transaction_id, email: person.email },
  });
  expect(paid.ok(), await paid.text()).toBe(true);
  await expect.poll(() => standing(request, person)).toMatch(/^(trialing|active)$/u);
}

/** What the stand-in was asked to pay back. */
export async function refunds(request: APIRequestContext, person: Person): Promise<string[]> {
  const state = await (await request.get(`${paddle}/__state`)).json();
  const customers = (state.customers as { id: string; email: string }[])
    .filter((customer) => customer.email === person.email)
    .map((customer) => customer.id);
  return (state.adjustments as { customer_id: string; totals: { total: string } }[])
    .filter((adjustment) => customers.includes(adjustment.customer_id))
    .map((adjustment) => adjustment.totals.total);
}

export async function standing(request: APIRequestContext, person: Person): Promise<string> {
  const allowance = await request.get(`/api/v1/workspaces/${person.workspaceID}/allowance`, {
    headers: bearer(person.token),
  });
  return (await allowance.json()).standing.state;
}

/** Changes the person's subscription at the stand-in, which tells the server. */
export async function atPaddle(
  request: APIRequestContext,
  person: Person,
  control: "renew" | "set",
  change: Record<string, unknown>,
) {
  const state = await (await request.get(`${paddle}/__state`)).json();
  const customers = (state.customers as { id: string; email: string }[])
    .filter((customer) => customer.email === person.email)
    .map((customer) => customer.id);
  const subscription = (state.subscriptions as { id: string; customer_id: string }[]).findLast(
    (item) => customers.includes(item.customer_id),
  );
  expect(subscription, "the subscription at Paddle").toBeTruthy();
  const answer = await request.post(`${paddle}/__${control}`, {
    data: { subscription_id: subscription!.id, ...change },
  });
  expect(answer.ok(), await answer.text()).toBe(true);
}

/**
 * Keeps the page to this machine. The payment page hands Paddle the customer's
 * address, so nothing may leave; Paddle's script comes from the stand-in.
 */
export async function stayInside(page: Page): Promise<string[]> {
  const blocked: string[] = [];
  await page.route(
    (url) => url.hostname !== "127.0.0.1" && url.protocol.startsWith("http"),
    async (route) => {
      const url = route.request().url();
      if (url === "https://cdn.paddle.com/paddle/v2/paddle.js") {
        return route.fulfill({ response: await page.request.get(`${paddle}/paddle.js`) });
      }
      blocked.push(url);
      return route.abort();
    },
  );
  return blocked;
}
