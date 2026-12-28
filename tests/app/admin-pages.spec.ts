import { randomUUID } from "node:crypto";
import { expect, test, type Page } from "@playwright/test";
import { execute } from "./database";
import { authenticatePage, createWorkspace, markHostedEdition, registerUser } from "./helpers";

const capture = process.env.OPENPOST_CAPTURE_LINKS;

async function signInAdmin(page: Page, request: Parameters<typeof registerUser>[0]) {
  const email = `instance-admin-${randomUUID()}@example.com`;
  const { token } = await registerUser(request, email);
  execute(`UPDATE users SET is_admin = TRUE WHERE email = '${email}'`);
  const workspace = await createWorkspace(request, token, "Operator desk");
  await authenticatePage(page, token);
  await page.setViewportSize({ width: 1440, height: 1000 });
  await page.emulateMedia({ reducedMotion: "reduce" });
  return { token, workspace, email };
}

function trend(values: number[]) {
  const start = Date.UTC(2026, 10, 20);
  return values.map((value, index) => ({
    date: new Date(start + index * 86_400_000).toISOString().slice(0, 10),
    value,
  }));
}

test("the instance overview says what needs attention, the totals and posts per platform", async ({
  page,
  request,
}) => {
  await signInAdmin(page, request);
  await page.route("**/api/v1/admin/overview", (route) =>
    route.fulfill({
      json: {
        total_users: 1284,
        new_users_last_30_days: 96,
        total_workspaces: 1530,
        published_last_30_days: 8412,
        published_this_month: 5210,
        paying_organizations: 212,
        failed_last_7_days: 7,
        failed_top_platform: "tiktok",
        reconnect_accounts: 4,
        reconnect_workspaces: 3,
        user_registration_trend: trend(Array.from({ length: 30 }, (_, i) => 1 + (i % 7))),
        publication_trend: trend(Array.from({ length: 30 }, (_, i) => 200 + i * 5)),
        platform_publications: [
          { platform: "youtube", count: 3420 },
          { platform: "tiktok", count: 2610 },
          { platform: "bluesky", count: 282 },
        ],
      },
    }),
  );
  await page.goto("/settings?tab=instance");
  const overview = page.getByTestId("instance-admin-overview");
  await expect(overview.getByTestId("instance-attention-count")).toHaveText("2");
  await expect(overview.locator('[data-attention="failed"]')).toContainText(
    "7 posts failed in the last 7 days",
  );
  await expect(overview.locator('[data-attention="failed"]')).toContainText("Mostly on TikTok");
  await expect(overview.locator('[data-attention="reconnect"]')).toContainText(
    "4 accounts need reconnecting",
  );
  await expect(overview.getByRole("definition")).toHaveText(["1,284", "1,530", "212", "5,210"]);
  await expect(overview.getByTestId("instance-platforms").getByRole("listitem")).toHaveCount(3);

  const total = overview.getByTestId("instance-trend-total");
  await expect(total).toHaveText("96");
  await overview.getByRole("tab", { name: "Posts out" }).click();
  await expect(total).toHaveText("8,412");
  if (capture)
    await page.screenshot({ path: "tmp/ux-review/admin-overview.png", animations: "disabled" });
});

test("the users page lists people beside the selected person's usage and Workspaces", async ({
  page,
  request,
}) => {
  await markHostedEdition(page);
  await signInAdmin(page, request);
  const tag = randomUUID().slice(0, 8);
  for (const name of ["first", "second"]) {
    const { token } = await registerUser(request, `${tag}-${name}@example.com`);
    await createWorkspace(request, token, `Studio ${name}`);
  }
  await page.goto("/settings?tab=users");
  const users = page.getByTestId("instance-admin-users");
  await users.getByRole("textbox", { name: "Search by name or email" }).fill(tag);
  await users.getByRole("button", { name: "Search", exact: true }).click();
  const directory = users.getByTestId("instance-user-directory");
  await expect(directory.getByRole("listitem")).toHaveCount(2);
  await expect(directory.getByRole("listitem").first()).toContainText("No active plan");

  // The newest sign-up opens first; choosing another person shows theirs.
  const detail = users.getByTestId("instance-user-detail");
  await expect(detail.getByTestId("instance-user-workspaces")).toHaveText(/Studio second/);
  await directory.getByRole("button", { name: new RegExp(`${tag}-first`) }).click();
  await expect(detail.getByTestId("instance-user-workspaces")).toHaveText(/Studio first/);
  await expect(detail.getByTestId("instance-user-usage").getByRole("listitem")).not.toHaveCount(0);

  // A plan can be given and taken back.
  const giving = page.getByRole("dialog");
  await detail.getByRole("button", { name: "Change plan" }).click();
  await giving.locator("#plan-select").click();
  await page.getByRole("option", { name: "Pro" }).click();
  await giving.getByRole("button", { name: "Apply plan" }).click();
  await expect(giving).toBeHidden();
  await expect(detail.getByRole("heading", { level: 2 })).toContainText("Pro");
  await expect(directory.getByRole("listitem").filter({ hasText: "Pro" })).toHaveCount(1);
  await detail.getByRole("button", { name: "Change plan" }).click();
  await giving.getByRole("button", { name: "Remove plan" }).click();
  await expect(giving).toBeHidden();
  await expect(detail.getByRole("heading", { level: 2 })).toContainText("No active plan");
  if (capture)
    await page.screenshot({ path: "tmp/ux-review/admin-users.png", animations: "disabled" });

  await users.getByRole("tab", { name: "Paid" }).click();
  await expect(directory).toContainText("No users match");
  for (const width of [390, 320]) {
    await page.setViewportSize({ width, height: 844 });
    await users.getByRole("tab", { name: "All" }).click();
    await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth)).toBe(width);
  }
  if (capture) await page.screenshot({ path: "tmp/ux-review/admin-users-390.png", fullPage: true });
});
