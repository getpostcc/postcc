// The plan page in every state, with the server's answers written here. What a
// plan does to a post, and paying for one, is walked in tests/plans.
import { expect, test, type APIRequestContext, type Page } from "@playwright/test";
import {
  authenticatePage,
  createWorkspace,
  markHostedEdition,
  registerUser,
  setDeploymentFeatures,
} from "./helpers";

type Standing = Record<string, unknown> & { state: string };

const NO_MONEY = /\$|free trial|pay|charge|card|invoice|cancel|renew/iu;

/** Somebody signed in whose plan page answers what `plan` holds at the time. */
async function planPage(
  page: Page,
  request: APIRequestContext,
  plan: { id: string; standing: Standing; items?: unknown[] },
) {
  const unique = Date.now().toString(36);
  const auth = await registerUser(request, `plan-page-${unique}@example.com`);
  const workspace = await createWorkspace(request, auth.token, `Plan page ${unique}`);
  await authenticatePage(page, auth.token);
  // The plan page belongs to hosted instances; the test server is not one.
  await markHostedEdition(page);
  await setDeploymentFeatures(page, { paid_plans_enabled: true });
  await page.route(`**/api/v1/workspaces/${workspace.id}/allowance`, (route) =>
    route.fulfill({
      json: {
        plan_id: plan.id,
        subscription_required: true,
        standing: {
          can_publish: false,
          on_sale: true,
          cancel_at_period_end: false,
          waiting_posts: 0,
          missed_posts: 0,
          ...plan.standing,
        },
        period_start: "2026-12-01T00:00:00Z",
        renews_at: "2027-01-01T00:00:00Z",
        items: plan.items ?? [],
        workspaces: { unlimited: true, limit: 0, used: 1 },
      },
    }),
  );
  await page.route("**/api/v1/billing/status?**", (route) =>
    route.fulfill({
      json: {
        organization_id: workspace.organization_id,
        workspace_id: workspace.id,
        provider: "paddle",
        status: plan.standing.state,
        plan_id: plan.id,
        billing_contact_email: "bills@example.com",
        can_manage_billing: true,
        access_restricted: false,
        cancel_at_period_end: false,
        provider_costs: [],
      },
    }),
  );
  await page.route("**/api/v1/billing/offer?**", (route) =>
    route.fulfill({
      json: {
        on_sale: true,
        can_manage_billing: true,
        ask_people: [],
        trial_days: 14,
        first_charge_at: "2027-01-11T12:00:00Z",
        suggested_plan_id: "founder",
        social_accounts: 1,
        team_members: 1,
      },
    }),
  );
  return workspace;
}

const states = [
  {
    name: "no plan",
    id: "",
    standing: { state: "none" },
    title: "No plan yet",
    next: "it starts with 14 days free",
    action: "Choose a plan",
  },
  {
    name: "a trial",
    id: "founder",
    standing: {
      state: "trialing",
      can_publish: true,
      billing_period: "monthly",
      ends_at: "2027-01-10T12:00:00Z",
    },
    title: "Starter",
    badge: "Free trial",
    next: "Free until January 10, 2027. After that it renews at $19 a month",
    action: "Change plan",
  },
  {
    name: "a paid year",
    id: "team",
    standing: {
      state: "active",
      can_publish: true,
      billing_period: "annual",
      ends_at: "2027-12-20T12:00:00Z",
    },
    title: "Pro",
    next: "$390 a year, plus tax. The next payment is on December 20, 2027.",
    action: "Change plan",
  },
  {
    name: "a failed payment",
    id: "founder",
    standing: { state: "past_due", billing_period: "monthly" },
    title: "Starter",
    badge: "Payment failed",
    next: "The last payment did not go through",
    action: "Update payment method",
  },
  {
    name: "a plan canceled for its end",
    id: "founder",
    standing: {
      state: "active",
      can_publish: true,
      billing_period: "monthly",
      ends_at: "2027-01-20T12:00:00Z",
      cancel_at_period_end: true,
    },
    title: "Starter",
    badge: "Canceled",
    next: "You can publish until January 20, 2027",
    action: "Keep the plan",
  },
  {
    name: "a plan that ended",
    id: "",
    standing: { state: "ended", ended_at: "2026-12-20T12:00:00Z" },
    title: "Your plan has ended",
    next: "It ended on December 20, 2026",
    action: "Choose a plan",
  },
];

for (const { name, title, badge, next, action, ...plan } of states) {
  test(`the plan page with ${name}`, async ({ page, request }) => {
    await planPage(page, request, plan);
    await page.goto("/settings?tab=plan");
    const current = page.getByTestId("plan-current");
    await expect(current.getByRole("heading", { level: 3 })).toContainText(title);
    await expect(current.getByTestId("plan-next")).toContainText(next);
    await expect(current.getByRole("button", { name: action, exact: true })).toBeVisible();
    if (badge) await expect(current.getByTestId("plan-badge")).toHaveText(badge);
    else await expect(current.getByTestId("plan-badge")).toHaveCount(0);
  });
}

test("a plan that was given is no matter of money, and lists every limit with what is used", async ({
  page,
  request,
}) => {
  await planPage(page, request, {
    id: "team",
    standing: { state: "gift", can_publish: true },
    items: [
      { key: "social_accounts", unlimited: false, limit: 20, used: 20 },
      { key: "team_members", unlimited: true, limit: 0, used: 2 },
      { key: "media_bytes_stored", unlimited: false, limit: 100_000_000_000, used: 1_500_000_000 },
    ],
  });
  await page.goto("/settings?tab=plan");
  await expect(page.getByTestId("plan-badge")).toHaveText("A gift from us");
  const bars = page.getByTestId("plan-usage-bars");
  const accounts = bars.locator('[data-limit="social_accounts"]');
  await expect(accounts).toContainText("20 of 20");
  await expect(accounts.getByRole("progressbar", { name: "Accounts" })).toHaveAttribute(
    "aria-valuenow",
    "20",
  );
  await expect(bars.locator('[data-limit="media_bytes_stored"]')).toContainText("1.5 GB of 100 GB");
  // A limit the plan does not have is named, with no bar to fill.
  const members = bars.locator('[data-limit="team_members"]');
  await expect(members).toContainText("2 used, no limit");
  await expect(members.getByRole("progressbar")).toHaveCount(0);

  await expect(page.locator("[data-plan-state=gift]")).not.toContainText(NO_MONEY);
  await expect(page.getByTestId("plan-payment-settings")).toHaveCount(0);
  await expect(page.getByTestId("plan-notice")).toHaveCount(0);
});

test("a paid plan is changed after seeing what it costs and what it pauses", async ({
  page,
  request,
}) => {
  const plan = {
    id: "team",
    standing: {
      state: "active",
      can_publish: true,
      billing_period: "monthly",
      ends_at: "2027-01-21T12:00:00Z",
    },
  };
  const workspace = await planPage(page, request, plan);
  const previews: unknown[] = [];
  await page.route("**/api/v1/billing/plan-change/preview", async (route) => {
    const body = route.request().postDataJSON();
    previews.push(body);
    const upgrade = body.plan_id === "agency";
    await route.fulfill({
      json: {
        plan_id: body.plan_id,
        billing_period: body.billing_period,
        current_plan_id: "team",
        current_billing_period: "monthly",
        action: upgrade ? "charge" : "credit",
        amount: upgrade ? 4000 : 1333,
        currency: "USD",
        recurring_amount: upgrade ? 9900 : 1900,
        next_billed_at: "2027-01-21T08:00:00Z",
        over: upgrade
          ? []
          : [
              { key: "social_accounts", limit: 5, used: 8 },
              { key: "team_members", limit: 1, used: 3 },
            ],
      },
    });
  });
  const changes: unknown[] = [];
  await page.route("**/api/v1/billing/plan-change", async (route) => {
    const body = route.request().postDataJSON();
    changes.push(body);
    if (body.plan_id === "agency") {
      await route.fulfill({
        status: 409,
        contentType: "application/problem+json",
        json: {
          title: "Conflict",
          status: 409,
          detail: "The payment for the change was declined, and the plan was not changed.",
          errors: [{ location: "plan_change", message: "payment_declined" }],
        },
      });
      return;
    }
    plan.id = body.plan_id;
    await route.fulfill({ json: { plan_id: body.plan_id, billing_period: body.billing_period } });
  });

  await page.goto("/settings?tab=plan");
  const choice = page.getByTestId("plan-change-choice");
  const dialog = page.getByTestId("plan-change-dialog");
  await page.getByRole("button", { name: "Change plan" }).click();
  await expect(choice.getByRole("radio", { name: /Pro/u })).toBeChecked();
  await expect(choice.getByRole("button", { name: "Switch to Pro" })).toBeDisabled();
  // The same plan billed by the year is a change too.
  await choice.getByRole("button", { name: /Annual/u }).click();
  await expect(choice.getByRole("button", { name: "Switch to Pro" })).toBeEnabled();
  await choice.getByRole("button", { name: "Monthly" }).click();

  // A card that cannot be charged leaves the plan as it was and says so.
  await choice.locator('[data-plan="agency"]').click();
  await choice.getByRole("button", { name: "Switch to Team" }).click();
  await expect(dialog).toContainText("Pay $40 now");
  await expect(dialog).toContainText("After that, $99 a month. Next bill on January 21, 2027.");
  await expect(dialog.getByTestId("plan-change-over")).toHaveCount(0);
  await dialog.getByRole("button", { name: "Pay and switch" }).click();
  await expect(dialog).toContainText("The payment was declined and your plan was not changed.");
  await expect(dialog.getByRole("button", { name: "Update payment method" })).toBeVisible();
  await dialog.getByRole("button", { name: "Cancel" }).click();

  await choice.locator('[data-plan="founder"]').click();
  await choice.getByRole("button", { name: "Switch to Starter" }).click();
  await expect(dialog).toContainText("$13.33 goes toward your next bills");
  const over = dialog.getByTestId("plan-change-over");
  await expect(over.locator('[data-over="social_accounts"]')).toHaveText(
    "3 of your 8 accounts will be paused, the ones connected last. The new limit is 5.",
  );
  await expect(over.locator('[data-over="team_members"]')).toContainText(
    "You have 3 members and the new limit is 1.",
  );
  await dialog.getByRole("button", { name: "Switch plan" }).click();
  await expect(dialog).toBeHidden();
  await expect(page.getByText("You are now on Starter")).toBeVisible();
  await expect(page.getByTestId("plan-current")).toContainText("$19 a month");

  const sent = { workspace_id: workspace.id, billing_period: "monthly" };
  expect(changes).toEqual([
    { ...sent, plan_id: "agency" },
    { ...sent, plan_id: "founder" },
  ]);
  expect(previews).toEqual(changes);
});
