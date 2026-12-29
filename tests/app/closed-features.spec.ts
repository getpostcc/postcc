import { randomUUID } from "node:crypto";
import type { APIRequestContext, Page } from "@playwright/test";
import { expect, test } from "@playwright/test";
import {
  addWorkspaceMember,
  authenticatePage,
  createWorkspace,
  markHostedEdition,
  registerUser,
  setDeploymentAI,
  setDeploymentFeatures,
} from "./helpers";

// A part of the product this server is not set up for has no entry anywhere,
// and its address says so in a sentence instead of an error. Every case here
// runs with the part on and off, because the first must stay as it was.

async function signedIn(page: Page, request: APIRequestContext) {
  const { token } = await registerUser(request, `closed-${randomUUID()}@example.com`);
  const workspace = await createWorkspace(request, token, "Launch studio");
  await authenticatePage(page, token);
  return { token, workspace };
}

const sidebarLink = (page: Page, name: string) =>
  page.locator('[data-slot="sidebar"]').getByRole("link", { name, exact: true });

for (const on of [true, false]) {
  const state = on ? "on" : "off";

  test(`client reviews ${state}: the Review page and the approver role`, async ({
    page,
    request,
    browser,
  }, testInfo) => {
    const owner = await signedIn(page, request);
    const approver = await addWorkspaceMember(
      request,
      owner.token,
      owner.workspace.id,
      `closed-approver-${randomUUID()}@example.com`,
      "approver",
    );
    const context = await browser.newContext({ baseURL: testInfo.project.use.baseURL });
    const client = await context.newPage();
    await authenticatePage(client, approver.token);
    const reviewRequests: string[] = [];
    client.on("request", (sent) => {
      if (sent.url().includes("/publication-reviews")) reviewRequests.push(sent.url());
    });
    await setDeploymentFeatures(client, { client_reviews_enabled: on });
    await client.goto("/publications");
    await expect(sidebarLink(client, "Posts")).toBeVisible();
    await expect(sidebarLink(client, "Review")).toHaveCount(on ? 1 : 0);

    await client.goto("/review");
    const closed = client.getByText("Client review is not available.");
    if (on) {
      await expect.poll(() => reviewRequests.length).toBeGreaterThan(0);
      await expect(closed).toHaveCount(0);
    } else {
      await expect(closed).toBeVisible();
      expect(reviewRequests).toEqual([]);
    }
    await context.close();

    // A Workspace of its own has no approver yet, so only the server decides.
    await createWorkspace(request, owner.token, "Second studio");
    await setDeploymentFeatures(page, { client_reviews_enabled: on });
    await page.goto("/settings?tab=members");
    await page.locator("#team-invite-role").click();
    const options = page.getByRole("option");
    await expect(options.filter({ hasText: "Editor" })).toBeVisible();
    await expect(options.filter({ hasText: "Approver" })).toHaveCount(on ? 1 : 0);
  });

  test(`payments ${state}: the plan page and the links that start a plan`, async ({
    page,
    request,
  }) => {
    const { workspace } = await signedIn(page, request);
    await markHostedEdition(page);
    await setDeploymentFeatures(page, { paid_plans_enabled: on });
    let plan = "none";
    await page.route(`**/api/v1/workspaces/${workspace.id}/allowance`, (route) =>
      route.fulfill({
        json: {
          plan_id: plan === "gift" ? "team" : "",
          subscription_required: true,
          standing: {
            state: plan,
            can_publish: plan === "gift",
            on_sale: on,
            cancel_at_period_end: false,
            waiting_posts: 0,
            missed_posts: 0,
          },
          period_start: "2026-12-01T00:00:00Z",
          renews_at: "2027-01-01T00:00:00Z",
          items: [],
          workspaces: { unlimited: false, limit: 1, used: 1 },
        },
      }),
    );
    await page.route("**/api/v1/billing/offer?**", (route) =>
      route.fulfill({
        json: {
          on_sale: on,
          can_manage_billing: true,
          ask_people: [],
          trial_days: 14,
          first_charge_at: "2027-01-11T12:00:00Z",
          suggested_plan_id: "founder",
          social_accounts: 0,
          team_members: 1,
        },
      }),
    );

    const later = "Plans are not on sale yet. Your drafts are kept.";
    const choose = page.getByRole("button", { name: "Choose a plan", exact: true });
    await page.goto("/settings?tab=plan");
    await expect(page.getByTestId("plan-next")).toContainText(
      on ? "it starts with 14 days free" : later,
      { timeout: 30_000 },
    );
    await expect(choose).toHaveCount(on ? 1 : 0);

    // A plan that was given is the same either way.
    plan = "gift";
    await page.reload();
    await expect(page.getByTestId("plan-badge")).toHaveText("A gift from us");
    await expect(choose).toHaveCount(0);
    plan = "none";

    // A notice about payments can only come where something can be paid.
    await page.goto("/settings?tab=notifications");
    await expect(page.getByText("Security action", { exact: true }).first()).toBeVisible();
    const billingNotice = page.getByText("Critical billing action", { exact: true });
    if (on) await expect(billingNotice.first()).toBeVisible();
    else await expect(billingNotice).toHaveCount(0);

    // The website's buttons lead here with the plan somebody picked there.
    const offer = page.waitForResponse(/\/api\/v1\/billing\/offer\?/u);
    await page.goto("/checkout?plan=team&billing_period=annual");
    const dialog = page.getByTestId("plan-dialog");
    await offer;
    if (on) {
      await expect(dialog).toBeVisible({ timeout: 30_000 });
      await expect(dialog.getByRole("radio", { name: /Pro/u })).toBeChecked();
      await expect(dialog).toContainText("$390");
      await expect(dialog.getByTestId("plan-continue")).toBeEnabled();
    } else {
      // While no plan is on sale the link ends on the home page, without a dialog.
      await expect(page).toHaveURL(/\/home$/u);
      await expect(page.getByRole("heading", { name: "Starter tasks" })).toBeVisible();
      await expect(dialog).toHaveCount(0);
    }
  });

  test(`link domains ${state}: the menu and the settings page`, async ({ page, request }) => {
    await signedIn(page, request);
    await setDeploymentFeatures(page, { short_links_enabled: on });
    await page.goto("/publications");
    await expect(sidebarLink(page, "Posts")).toBeVisible();
    await expect(sidebarLink(page, "Links")).toHaveCount(on ? 1 : 0);

    await page.goto("/settings?tab=general");
    await expect(page.getByRole("heading", { name: "General", exact: true })).toBeVisible();
    await expect(page.locator("#link-domains")).toHaveCount(on ? 1 : 0);

    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto("/publications");
    await page.getByRole("button", { name: "More", exact: true }).click();
    const menu = page.getByRole("menu");
    await expect(menu.getByRole("menuitem", { name: "Profile", exact: true })).toBeVisible();
    await expect(menu.getByRole("menuitem", { name: "Links", exact: true })).toHaveCount(
      on ? 1 : 0,
    );
  });

  test(`AI ${state}: Create, Studio, Prompts, Templates, Automations and the editors`, async ({
    page,
    request,
  }) => {
    await signedIn(page, request);
    await setDeploymentAI(page, on);
    const voices = page.getByRole("main").getByRole("link", { name: "Voice profiles" });

    await page.goto("/ideate");
    await expect(page.getByRole("heading", { level: 1 })).toBeVisible();
    await expect(voices).toHaveCount(on ? 1 : 0);

    await page.goto("/studio");
    await expect(page.getByRole("main").getByRole("link", { name: "Templates" })).toBeVisible();
    await expect(voices).toHaveCount(on ? 1 : 0);
    await expect(page.getByRole("main").getByRole("link", { name: "Prompts" })).toHaveCount(
      on ? 1 : 0,
    );

    await page.goto("/prompts");
    await expect(page.getByRole("heading", { level: 1, name: "Prompts" })).toBeVisible();
    await expect(page.getByRole("button", { name: "Add prompt", exact: true })).toHaveCount(
      on ? 1 : 0,
    );
    await expect(page.getByText("Writing help isn’t available right now")).toHaveCount(on ? 0 : 1);

    await page.goto("/templates?kind=memes");
    await page.getByRole("tab", { name: "Meme", exact: true }).click();
    await expect(page.getByText("Built-in templates")).toBeVisible();
    await expect(page.getByRole("tab", { name: "Ideas", exact: true })).toHaveCount(on ? 1 : 0);

    await page.goto("/workflows");
    await page.getByRole("button", { name: "New workflow", exact: true }).click();
    await page.getByRole("button", { name: "Add step", exact: true }).click();
    const picker = page.getByRole("complementary", { name: "What happens next?" });
    await expect(picker).toBeVisible();
    await expect(picker.getByText("AI", { exact: true })).toHaveCount(on ? 1 : 0);

    await page.goto("/image-editor/new");
    await page.getByRole("button", { name: /^Instagram square/ }).click();
    await expect(page.getByRole("application", { name: "Design canvas" })).toBeVisible({
      timeout: 30_000,
    });
    // Its button says when the design is open to an agent, which is at once here.
    await expect(page.getByRole("button", { name: /^(Assistant|Agent connected)/ })).toHaveCount(
      on ? 1 : 0,
    );

    await page.goto("/video-editor/new");
    await expect(page.getByRole("button", { name: "Export", exact: true }).first()).toBeVisible({
      timeout: 30_000,
    });
    await expect(page.getByRole("button", { name: "Assistant", exact: true })).toHaveCount(
      on ? 1 : 0,
    );
  });
}
