import { expect, test } from "@playwright/test";
import {
  authenticatePage,
  createWorkspace,
  markHostedEdition,
  registerUser,
  setDeploymentFeatures,
} from "./helpers";

test.describe("billing recovery", () => {
  interface BillingRecoveryFixture {
    organization_id: string;
    workspace_id: string;
    provider: "paddle";
    status: "active" | "past_due";
    plan_id: string;
    can_manage_billing: boolean;
    access_restricted: boolean;
    past_due_since?: string;
    cancel_at_period_end: boolean;
    limits: Record<string, number>;
    usage: Record<string, number>;
    period_start: string;
    provider_costs: unknown[];
  }

  test("failed-payment recovery stays account-wide, permission-aware, and clears from provider truth", async ({
    page,
    request,
  }) => {
    const unique = Date.now().toString(36);
    const auth = await registerUser(request, `billing-recovery-${unique}@example.com`);
    const workspace = await createWorkspace(request, auth.token, `Billing recovery ${unique}`);
    let billingStatus: BillingRecoveryFixture = {
      organization_id: workspace.organization_id,
      workspace_id: workspace.id,
      provider: "paddle",
      status: "past_due",
      plan_id: "team",
      can_manage_billing: true,
      access_restricted: true,
      past_due_since: "2026-08-09T12:00:00Z",
      cancel_at_period_end: false,
      limits: {},
      usage: {},
      period_start: "2026-08-01T00:00:00Z",
      provider_costs: [],
    };
    const recoveryRequests: unknown[] = [];

    await page.route("**/api/v1/billing/status?**", async (route) => {
      await route.fulfill({
        contentType: "application/json",
        json: billingStatus,
      });
    });
    await page.route("**/api/v1/billing/portal", async (route) => {
      if (route.request().method() !== "POST") {
        await route.continue();
        return;
      }
      recoveryRequests.push(route.request().postDataJSON());
      await route.fulfill({
        contentType: "application/json",
        json: { url: "/settings?tab=plan&recovery=1" },
      });
    });

    await authenticatePage(page, auth.token);
    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto("/publications");
    test.skip(
      (await page.locator('meta[name="openpost-edition"][content="cloud"]').count()) === 0,
      "Billing recovery is hosted-only",
    );

    const notice = page.getByTestId("billing-recovery-notice");
    await expect(notice).toBeVisible();
    await expect(notice).toContainText("Payment action required");
    await expect(notice).toContainText("Past due since");
    await expect(notice).toContainText("paid plan access is restricted");

    await notice.getByRole("button", { name: "Update payment method" }).click();
    await expect(page).toHaveURL(/\/settings\?tab=plan&recovery=1$/);
    expect(recoveryRequests).toEqual([
      {
        workspace_id: workspace.id,
        purpose: "update_payment_method",
      },
    ]);

    const recoveryCard = page.getByTestId("billing-recovery-card");
    await expect(recoveryCard).toBeVisible();
    await expect(recoveryCard).toContainText("Payment recovery");
    await expect(recoveryCard).toContainText(
      "OpenPost restores paid-plan access after Paddle confirms recovery.",
    );
    await expect(recoveryCard.getByRole("button", { name: "Update payment method" })).toBeVisible();

    billingStatus = {
      ...billingStatus,
      status: "active",
      access_restricted: false,
      past_due_since: undefined,
    };
    await page.evaluate(() => window.dispatchEvent(new Event("focus")));
    await expect(page.getByTestId("billing-recovery-notice")).toHaveCount(0);
    await expect(page.getByTestId("billing-recovery-card")).toHaveCount(0);

    billingStatus = {
      ...billingStatus,
      status: "past_due",
      can_manage_billing: false,
      access_restricted: true,
      past_due_since: "2026-08-09T12:00:00Z",
    };
    await page.goto("/publications");
    const memberNotice = page.getByTestId("billing-recovery-notice");
    await expect(memberNotice).toBeVisible();
    await expect(memberNotice).toContainText(
      "Ask an organization owner or admin to update the payment method.",
    );
    await expect(memberNotice.getByRole("button", { name: "Update payment method" })).toHaveCount(
      0,
    );
    expect(recoveryRequests).toHaveLength(1);
  });
});

test("a paying organization's plan page lists every limit with what is used", async ({
  page,
  request,
}) => {
  const unique = Date.now().toString(36);
  const auth = await registerUser(request, `paid-plan-page-${unique}@example.com`);
  const workspace = await createWorkspace(request, auth.token, `Paid plan ${unique}`);
  await authenticatePage(page, auth.token);
  // The plan page belongs to hosted instances; the test server is not one.
  await markHostedEdition(page);
  const item = (key: string, limit: number, used: number, more = {}) => ({
    key,
    unlimited: false,
    limit,
    granted: 0,
    used,
    queued: 0,
    ...more,
  });
  await page.route(`**/api/v1/workspaces/${workspace.id}/allowance`, (route) =>
    route.fulfill({
      json: {
        plan_id: "team",
        subscription_required: false,
        period_start: "2026-12-01T00:00:00Z",
        renews_at: "2027-01-01T00:00:00Z",
        items: [
          item("publications_monthly", 0, 12, { unlimited: true }),
          item("social_accounts", 20, 20),
          item("team_members", 5, 2),
          item("ai_actions_monthly", 600, 30),
          item("media_bytes_stored", 50_000_000_000, 1_500_000_000),
        ],
        published_video_days: 30,
      },
    }),
  );
  let provider = "paddle";
  await page.route("**/api/v1/billing/status?**", (route) =>
    route.fulfill({
      json: {
        organization_id: workspace.organization_id,
        workspace_id: workspace.id,
        provider,
        status: "active",
        plan_id: "team",
        can_manage_billing: true,
        access_restricted: false,
        cancel_at_period_end: false,
        limits: { media_bytes_uploaded_monthly: 50_000_000_000 },
        usage: { media_bytes_uploaded_monthly: 1_500_000_000 },
        period_start: "2026-12-01T00:00:00Z",
        provider_costs: [],
      },
    }),
  );

  await page.goto("/settings?tab=plan");
  const bars = page.getByTestId("billing-plan-usage").getByTestId("plan-usage-bars");
  await expect(bars.locator("[data-limit]")).toHaveCount(5);
  await expect(bars.locator('[data-limit="social_accounts"]')).toContainText("20 of 20");
  await expect(
    bars.locator('[data-limit="social_accounts"]').getByRole("progressbar", { name: "Accounts" }),
  ).toHaveAttribute("aria-valuenow", "20");
  await expect(bars.locator('[data-limit="team_members"]')).toContainText("2 of 5");
  await expect(bars.locator('[data-limit="media_bytes_stored"]')).toContainText("1.5 GB of 50 GB");
  // A limit the plan does not have is named, with no bar to fill.
  const posts = bars.locator('[data-limit="publications_monthly"]');
  await expect(posts).toContainText("12 used, no limit");
  await expect(posts.getByRole("progressbar")).toHaveCount(0);
  await expect(page.getByTestId("billing-provider-boundary")).toBeVisible();

  // A plan an administrator gave has no payment to change or cancel.
  provider = "admin";
  await page.reload();
  await expect(bars.locator("[data-limit]")).toHaveCount(5);
  await expect(page.getByTestId("billing-provider-boundary")).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Customer portal" })).toHaveCount(0);
});

test("a paying organization changes plan and add-ons after seeing what it costs and what it pauses", async ({
  page,
  request,
}) => {
  const unique = Date.now().toString(36);
  const auth = await registerUser(request, `plan-change-${unique}@example.com`);
  const workspace = await createWorkspace(request, auth.token, `Plan change ${unique}`);
  await authenticatePage(page, auth.token);
  await markHostedEdition(page);
  await setDeploymentFeatures(page, { paid_plans_enabled: true });
  let planID = "team";
  let extraAccounts = 0;
  await page.route(`**/api/v1/workspaces/${workspace.id}/allowance`, (route) =>
    route.fulfill({
      json: {
        plan_id: planID,
        subscription_required: false,
        period_start: "2026-12-01T00:00:00Z",
        renews_at: "2027-01-01T00:00:00Z",
        items: [],
        published_video_days: 0,
      },
    }),
  );
  await page.route("**/api/v1/billing/status?**", (route) =>
    route.fulfill({
      json: {
        organization_id: workspace.organization_id,
        workspace_id: workspace.id,
        provider: "paddle",
        status: "active",
        plan_id: planID,
        billing_period: "monthly",
        add_on: { key: "account", quantity: extraAccounts, max_quantity: 10, available: true },
        can_manage_billing: true,
        access_restricted: false,
        cancel_at_period_end: false,
        provider_costs: [],
      },
    }),
  );
  const previews: unknown[] = [];
  await page.route("**/api/v1/billing/plan-change/preview", async (route) => {
    const body = route.request().postDataJSON();
    previews.push(body);
    if (body.add_on_quantity !== undefined) {
      await route.fulfill({
        json: {
          plan_id: body.plan_id,
          billing_period: body.billing_period,
          current_plan_id: body.plan_id,
          current_billing_period: "monthly",
          action: "charge",
          amount: 800,
          currency: "USD",
          recurring_amount: 3100,
          next_billed_at: "2027-01-21T08:00:00Z",
          add_on_quantity: body.add_on_quantity,
          over: [],
        },
      });
      return;
    }
    const upgrade = body.plan_id === "agency";
    await route.fulfill({
      json: {
        plan_id: body.plan_id,
        billing_period: body.billing_period,
        current_plan_id: "team",
        current_billing_period: "monthly",
        action: upgrade ? "charge" : "credit",
        amount: upgrade ? 2667 : 4000,
        currency: "USD",
        recurring_amount: upgrade ? 9900 : 1900,
        next_billed_at: "2027-01-21T08:00:00Z",
        add_on_quantity: body.plan_id === "team" ? extraAccounts : 0,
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
    planID = body.plan_id;
    extraAccounts = body.add_on_quantity ?? 0;
    await route.fulfill({
      json: {
        plan_id: body.plan_id,
        billing_period: body.billing_period,
        add_on_quantity: extraAccounts,
      },
    });
  });

  await page.goto("/settings?tab=plan");
  await page.getByText("Compare or change plan", { exact: true }).click();
  const cards = page.getByTestId("billing-plan-cards");
  const dialog = page.getByTestId("plan-change-dialog");
  await expect(
    cards.locator('[data-plan="team"]').getByRole("button", { name: "Current plan" }),
  ).toBeDisabled();
  // The same plan billed by the year is a change too.
  await page.getByRole("button", { name: "Annual", exact: true }).click();
  await expect(
    cards.locator('[data-plan="team"]').getByRole("button", { name: "Switch to Pro" }),
  ).toBeEnabled();
  await page.getByRole("button", { name: "Monthly", exact: true }).click();

  // A card that cannot be charged leaves the plan as it was and says so.
  await cards
    .locator('[data-plan="agency"]')
    .getByRole("button", { name: "Switch to Team" })
    .click();
  await expect(dialog).toContainText("Pay $26.67 now");
  await expect(dialog).toContainText("After that, $99 a month. Next bill on January 21, 2027.");
  await expect(dialog.getByTestId("plan-change-over")).toHaveCount(0);
  await dialog.getByRole("button", { name: "Pay and switch" }).click();
  await expect(dialog).toContainText("The payment was declined and your plan was not changed.");
  await expect(dialog.getByRole("button", { name: "Update payment method" })).toBeVisible();
  await dialog.getByRole("button", { name: "Cancel" }).click();

  await cards
    .locator('[data-plan="founder"]')
    .getByRole("button", { name: "Switch to Starter" })
    .click();
  await expect(dialog).toContainText("$40 goes toward your next bills");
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
  await expect(
    cards.locator('[data-plan="founder"]').getByRole("button", { name: "Current plan" }),
  ).toBeDisabled();

  // More accounts are bought by the unit on the plan in force, up to its cap.
  const addOn = page.getByTestId("billing-add-on");
  await expect(addOn).toContainText("$4 each a month");
  await expect(addOn).toContainText("up to 10 on this plan");
  const units = addOn.getByRole("spinbutton", { name: "Extra accounts" });
  const changeUnits = addOn.getByRole("button", { name: "Change" });
  await expect(units).toHaveValue("0");
  await expect(changeUnits).toBeDisabled();
  await units.fill("11");
  await expect(changeUnits).toBeDisabled();
  await units.fill("3");
  await changeUnits.click();
  await expect(dialog.getByRole("heading", { name: "Extra accounts: 3" })).toBeVisible();
  await expect(dialog).toContainText("Pay $8 now");
  await expect(dialog).toContainText("After that, $31 a month.");
  await dialog.getByRole("button", { name: "Pay and confirm" }).click();
  await expect(dialog).toBeHidden();
  await expect(page.getByText("Your add-ons are updated")).toBeVisible();
  await expect(units).toHaveValue("3");
  await expect(changeUnits).toBeDisabled();

  // Units the next plan also offers move with the subscription, and the dialog says so.
  await cards.locator('[data-plan="team"]').getByRole("button", { name: "Switch to Pro" }).click();
  await expect(dialog.getByTestId("plan-change-carried")).toHaveText(
    "Extra accounts kept: 3. The amounts include them.",
  );
  await dialog.getByRole("button", { name: "Cancel" }).click();

  const sent = { workspace_id: workspace.id, billing_period: "monthly" };
  const sentInOrder = [
    { ...sent, plan_id: "agency" },
    { ...sent, plan_id: "founder" },
    { ...sent, plan_id: "founder", add_on_quantity: 3 },
  ];
  expect(previews).toEqual([...sentInOrder, { ...sent, plan_id: "team" }]);
  expect(changes).toEqual(sentInOrder);
});
