import { randomUUID } from "node:crypto";
import { expect, test, type ConsoleMessage, type Page } from "@playwright/test";
import {
  authenticatePage,
  createPublication,
  createWorkspace,
  registerUser,
  expectPostText,
} from "./helpers";
import { expectNoSeriousAccessibilityViolations } from "./accessibility";
import { execute } from "./database";

test.describe("home", () => {
  test("the starter tasks follow the workspace from its first account to a weekly goal", async ({
    page,
    request,
  }) => {
    const auth = await registerUser(request, `home-guide-${randomUUID()}@example.com`);
    const workspace = await createWorkspace(request, auth.token, "First run workspace");
    await authenticatePage(page, auth.token, { interfaceMode: "simple" });
    await page.goto("/home");
    const guide = page.getByTestId("home-guide");
    const step = (key: string) => guide.locator(`[data-step="${key}"]`);
    await expect(guide.getByText("0 of 7 done", { exact: true })).toBeVisible();
    // The tasks stand in the order a first post is made: an account, a draft, then the post.
    await expect(guide.getByText("Next: Connect an account", { exact: true })).toBeVisible();
    expect(
      await guide
        .locator("[data-step]")
        .evaluateAll((rows) => rows.map((row) => row.getAttribute("data-step"))),
    ).toEqual([
      "first_account",
      "first_draft",
      "first_post",
      "weekly_goal",
      "second_language",
      "second_platform",
      "three_in_week",
    ]);
    await expect(guide.locator('[data-state="open"]')).toHaveCount(7);
    // The app's own mark leads back here.
    await expect(page.getByTestId("sidebar-home-brand")).toHaveAttribute("href", "/home");
    // The rest of Home is there from the first visit: seven days, each an open slot.
    const week = page.getByTestId("home-upcoming");
    await expect(week.locator("[data-day]")).toHaveCount(7);
    await expect(week.getByRole("button", { name: /^New post on / })).toHaveCount(7);
    // The tasks fold away and stay folded.
    await guide.getByRole("button", { name: "Hide tasks", exact: true }).click();
    await expect(step("first_account")).toBeHidden();
    await page.reload();
    await expect(step("first_account")).toBeHidden();
    await guide.getByRole("button", { name: "Show tasks", exact: true }).click();

    // A task leads to where it is done.
    await step("first_account").getByRole("button", { name: "Go", exact: true }).click();
    await expect(page).toHaveURL(/\/accounts/);

    execute(`INSERT INTO social_accounts
      (id,workspace_id,slug,platform,account_id,account_username,access_token_encrypted,is_active)
      VALUES ('${randomUUID()}','${workspace.id}','first','bluesky','did:plc:first','first.test','',true)`);
    const draft = await createPublication(request, auth.token, workspace.id, "First post");
    await page.goto("/home");
    await expect(guide.getByText("2 of 7 done", { exact: true })).toBeVisible();
    await expect(step("first_draft")).toHaveAttribute("data-state", "done");
    await expect(step("first_account")).toHaveAttribute("data-state", "done");
    // Publishing continues the saved draft.
    await step("first_post").getByRole("button", { name: "Go", exact: true }).click();
    await expect(page).toHaveURL(new RegExp(`/publications/${draft.id}$`));

    execute(
      `UPDATE publications SET status = 'scheduled', scheduled_at = now() + interval '1 day' WHERE id = '${draft.id}'`,
    );
    await page.goto("/home");
    await expect(guide.getByText("3 of 7 done", { exact: true })).toBeVisible();
    // The goal task opens the goal where it is set.
    await step("weekly_goal").getByRole("button", { name: "Go", exact: true }).click();
    const dialog = page.getByRole("dialog");
    await expect(dialog.getByRole("radio", { name: "3 a week", exact: true })).toBeChecked();
    await dialog.getByRole("button", { name: "Save", exact: true }).click();
    await expect(dialog).toBeHidden();
    await page.reload();
    await expect(guide.getByText("4 of 7 done", { exact: true })).toBeVisible();
    // Translating a post is counted where the server counts it; the task follows that count.
    execute(`INSERT INTO usage_counters (workspace_id, metric, period_start, value)
      VALUES ('${workspace.id}', 'post_translations_monthly', date_trunc('month', now()), 1)`);
    await page.goto("/home");
    await expect(guide.getByText("5 of 7 done", { exact: true })).toBeVisible();
    await expect(step("second_language")).toHaveAttribute("data-state", "done");

    // A task can be skipped and put back; with nothing left the card leaves and the page says so once.
    await step("second_platform").getByRole("button", { name: "Skip", exact: true }).click();
    await expect(step("second_platform")).toHaveAttribute("data-state", "skipped");
    await step("second_platform").getByRole("button", { name: "Restore", exact: true }).click();
    await expect(step("second_platform")).toHaveAttribute("data-state", "open");
    await step("second_platform").getByRole("button", { name: "Skip", exact: true }).click();
    await step("three_in_week").getByRole("button", { name: "Skip", exact: true }).click();
    const workbench = page.getByTestId("home-workbench");
    await expect(workbench.getByText("All set. Your first post is on its way.")).toBeVisible();
    await expect(guide).toHaveCount(0);
    // The post sits on tomorrow's row, which is no longer an open slot.
    await expect(
      week
        .locator("[data-day]")
        .nth(1)
        .getByRole("link", { name: /First post/ }),
    ).toBeVisible();
    await expect(week.getByRole("button", { name: /^New post on / })).toHaveCount(6);
    await page.reload();
    await expect(workbench).toBeVisible();
    await expect(workbench.getByText("All set. Your first post is on its way.")).toHaveCount(0);
    await expect(guide).toHaveCount(0);
  });

  test("once the first post is out, the week leads and the tasks fold below it", async ({
    page,
    request,
  }) => {
    const auth = await registerUser(request, `home-working-${randomUUID()}@example.com`);
    const workspace = await createWorkspace(request, auth.token, "Working workspace");
    execute(`INSERT INTO social_accounts
      (id,workspace_id,slug,platform,account_id,account_username,access_token_encrypted,is_active)
      VALUES ('${randomUUID()}','${workspace.id}','first','bluesky','did:plc:working','working.test','',true)`);
    const post = await createPublication(request, auth.token, workspace.id, "Out tomorrow");
    execute(
      `UPDATE publications SET status = 'scheduled', scheduled_at = now() + interval '1 day' WHERE id = '${post.id}'`,
    );
    await authenticatePage(page, auth.token, { interfaceMode: "simple" });
    await page.goto("/home");
    const guide = page.getByTestId("home-guide");
    const week = page.getByTestId("home-upcoming");
    await expect(guide.getByText("3 of 7 done", { exact: true })).toBeVisible();
    await expect(week.getByRole("link", { name: /Out tomorrow/ })).toBeVisible();
    // The questions set up a first post, so a team that has one is not asked.
    await expect(page.getByTestId("home-questions")).toHaveCount(0);
    // The week comes first; the tasks are folded under it.
    const weekBox = (await week.boundingBox())!;
    const guideBox = (await guide.boundingBox())!;
    expect(weekBox.y + weekBox.height).toBeLessThanOrEqual(guideBox.y);
    await expect(guide.locator('[data-step="weekly_goal"]')).toBeHidden();
    // Folded, the card still starts the next task.
    await expect(guide.getByText("Next: Set a weekly goal", { exact: true })).toBeVisible();
    await guide.getByRole("button", { name: "Go", exact: true }).click();
    await expect(page.getByRole("dialog").getByRole("radio", { name: "3 a week" })).toBeChecked();
    await page.keyboard.press("Escape");
    // Opening the list is remembered like any other choice.
    await guide.getByRole("button", { name: "Show tasks", exact: true }).click();
    await expect(guide.locator('[data-step="weekly_goal"]')).toBeVisible();
    await page.reload();
    await expect(guide.locator('[data-step="weekly_goal"]')).toBeVisible();
  });

  test("the sign-up questions set the first post's platforms and offer a team its invite task", async ({
    page,
    request,
  }) => {
    const auth = await registerUser(request, `home-questions-${randomUUID()}@example.com`);
    const workspace = await createWorkspace(request, auth.token, "Questions workspace");
    await authenticatePage(page, auth.token, { interfaceMode: "simple" });
    await page.goto("/home");
    const questions = page.getByTestId("home-questions");
    const guide = page.getByTestId("home-guide");
    await expect(guide.getByText("0 of 7 done", { exact: true })).toBeVisible();
    await expect(guide.locator('[data-step="invite_colleague"]')).toHaveCount(0);
    // One prominent button at a time: while the questions are asked, that is theirs.
    const connect = guide
      .locator('[data-step="first_account"]')
      .getByRole("button", { name: "Go", exact: true });
    await expect(connect).toHaveAttribute("data-action-intent", "ordinary");

    await questions.getByRole("radio", { name: "Long videos", exact: true }).click();
    await questions.getByRole("radio", { name: "A team", exact: true }).click();
    await questions.getByRole("button", { name: "Done", exact: true }).click();
    // Answered once for the whole team: the card leaves and stays away.
    await expect(questions).toHaveCount(0);
    await expect(guide.getByText("0 of 8 done", { exact: true })).toBeVisible();
    await expect(connect).toHaveAttribute("data-action-intent", "primary");
    const invite = guide.locator('[data-step="invite_colleague"]');
    await expect(invite).toHaveAttribute("data-state", "open");
    await page.reload();
    await expect(guide).toBeVisible();
    await expect(questions).toHaveCount(0);
    const stored = await request.get(`/api/v1/workspaces/${workspace.id}/starter-tasks`, {
      headers: { Authorization: `Bearer ${auth.token}` },
    });
    expect((await stored.json()).profile).toEqual({
      answered: true,
      content_kind: "long_video",
      team_use: "team",
    });

    // The invite task leads to where colleagues are invited.
    await invite.getByRole("button", { name: "Go", exact: true }).click();
    await expect(page).toHaveURL(/\/settings\?tab=members/);

    // A first post starts on the platforms long videos go to.
    await page.goto("/");
    await expect(
      page.getByTestId("simple-composer-trial-platforms").getByRole("button", { pressed: true }),
    ).toHaveText(["YouTube", "Facebook"]);
  });

  test("skipping the sign-up questions asks nothing again and changes nothing", async ({
    page,
    request,
  }) => {
    const auth = await registerUser(request, `home-questions-skip-${randomUUID()}@example.com`);
    await createWorkspace(request, auth.token, "Skipped questions");
    await authenticatePage(page, auth.token, { interfaceMode: "simple" });
    await page.goto("/home");
    const questions = page.getByTestId("home-questions");
    await questions.getByRole("button", { name: "Skip", exact: true }).click();
    await expect(questions).toHaveCount(0);
    await page.reload();
    const guide = page.getByTestId("home-guide");
    await expect(guide.getByText("0 of 7 done", { exact: true })).toBeVisible();
    await expect(questions).toHaveCount(0);
    await page.goto("/");
    await expect(
      page.getByTestId("simple-composer-trial-platforms").getByRole("button", { pressed: true }),
    ).toHaveText(["YouTube", "TikTok", "Instagram"]);
  });

  test("naming the first workspace says what it is for and leads straight to Home", async ({
    page,
    request,
  }) => {
    const auth = await registerUser(request, `home-first-name-${randomUUID()}@example.com`);
    await authenticatePage(page, auth.token, { interfaceMode: "simple" });
    // The hosted service starts on Home; this server would open the publish page.
    await page.addInitScript(() => localStorage.setItem("openpost-landing", "posts"));
    await page.goto("/");
    await expect(page).toHaveURL(/\/onboarding/);
    await expect(
      page.getByText(
        "Name it after your brand or team. Your accounts and posts are kept here, and you can change the name later.",
      ),
    ).toBeVisible();
    await page.getByLabel("Workspace name", { exact: true }).fill("Corner bakery");
    const visited: string[] = [];
    page.on("framenavigated", () => visited.push(new URL(page.url()).pathname));
    await page.locator("form button[type=submit]").click();
    await expect(page.getByTestId("home-guide")).toBeVisible();
    // No stop in between, which would show nothing.
    expect(visited).toEqual(["/home"]);
  });

  test("Home shows its shape at once while the first answers are on their way", async ({
    page,
    request,
  }) => {
    const auth = await registerUser(request, `home-frame-${randomUUID()}@example.com`);
    const workspace = await createWorkspace(request, auth.token, "Slow answers workspace");
    await authenticatePage(page, auth.token, { interfaceMode: "simple" });
    let release = () => {};
    const held = new Promise<void>((resolve) => (release = resolve));
    await page.route(`**/api/v1/workspaces/${workspace.id}/starter-tasks`, async (route) => {
      await held;
      await route.continue();
    });
    await page.goto("/home");
    // The greeting and the outline of the cards stand there instead of an empty page.
    const frame = page.getByTestId("home-frame");
    await expect(frame).toBeVisible();
    await expect(page.getByRole("heading", { level: 1 })).toHaveText(
      /Good (morning|afternoon|evening), /,
    );
    await expect(page.getByTestId("home-guide")).toHaveCount(0);
    release();
    await expect(page.getByTestId("home-guide")).toBeVisible();
    await expect(frame).toHaveCount(0);
  });

  test("skipping the guide shows what needs attention and stays skipped", async ({
    page,
    request,
  }) => {
    const auth = await registerUser(request, `home-skip-${randomUUID()}@example.com`);
    const workspace = await createWorkspace(request, auth.token, "Skipped guide workspace");
    const post = await createPublication(request, auth.token, workspace.id, "Stuck post");
    execute(`UPDATE publications SET status = 'failed' WHERE id = '${post.id}'`);
    await createPublication(request, auth.token, workspace.id, "Half-written post");
    await authenticatePage(page, auth.token, { interfaceMode: "simple" });
    // Opening the app lands on Home in the short navigation.
    await page.addInitScript(() => localStorage.setItem("openpost-landing", "posts"));
    await page.goto("/");
    await expect(page).toHaveURL(/\/home$/);
    await page.getByRole("button", { name: "Skip the guide", exact: true }).click();
    await expect(page.getByTestId("home-guide")).toHaveCount(0);
    const failed = page.getByTestId("home-failed");
    await expect(failed.getByText("Stuck post", { exact: true })).toBeVisible();
    await failed.getByRole("link", { name: "See all and retry", exact: true }).click();
    await expect(page).toHaveURL(/\/publications\?tab=failed$/);
    await expect(page.getByTestId("failed-count")).toHaveText("1");
    await page.goto("/home");
    await expect(page.getByTestId("home-workbench")).toBeVisible();
    await expect(page.getByTestId("home-guide")).toHaveCount(0);

    // Nobody's assistant has called in yet, so home gives the address to
    // connect one. Closing the card keeps it closed.
    const assistant = page.getByTestId("home-assistant");
    await expect(assistant.getByLabel("Address to enter", { exact: true })).toHaveValue(
      new RegExp(`^${new URL(page.url()).origin}/mcp$`),
    );
    await expect(assistant.getByRole("link", { name: "Setup steps", exact: true })).toHaveAttribute(
      "href",
      /\/settings\?tab=assistant$/,
    );
    await assistant.getByRole("button", { name: "Dismiss", exact: true }).click();
    await expect(assistant).toHaveCount(0);
    await page.reload();
    await expect(page.getByTestId("home-workbench")).toBeVisible();
    await expect(assistant).toHaveCount(0);

    // Unfinished work is listed, and an empty day starts a post for that date.
    await expect(
      page.getByTestId("home-drafts").getByRole("link", { name: /Half-written post/ }),
    ).toBeVisible();
    const today = await page.evaluate(() => {
      const now = new Date();
      const pad = (value: number) => String(value).padStart(2, "0");
      return `${now.getFullYear()}-${pad(now.getMonth() + 1)}-${pad(now.getDate())}`;
    });
    await page
      .getByTestId("home-upcoming")
      .getByRole("button", { name: /^New post on / })
      .first()
      .click();
    await expect(page).toHaveURL(new RegExp(`/\\?date=${today}&workspace_id=${workspace.id}$`));
  });

  test("a plan without room for another workspace says so instead of offering the form", async ({
    page,
    request,
  }) => {
    const auth = await registerUser(request, `workspace-limit-${randomUUID()}@example.com`);
    const workspace = await createWorkspace(request, auth.token, "Only one");
    await page.route(`**/api/v1/workspaces/${workspace.id}/allowance`, async (route) => {
      const response = await route.fetch();
      await route.fulfill({
        response,
        json: {
          ...(await response.json()),
          workspaces: { unlimited: false, limit: 1, used: 1 },
        },
      });
    });
    await authenticatePage(page, auth.token);
    await page.goto("/publications");
    await page.getByRole("button", { name: /Switch workspace/ }).click();
    await page.getByRole("menuitem", { name: "Create workspace" }).click();
    const dialog = page.getByRole("dialog");
    await expect(dialog).toContainText("Your plan includes 1 workspace.");
    await expect(dialog.getByRole("textbox")).toHaveCount(0);
    await dialog.getByRole("button", { name: "Close", exact: true }).click();
    await expect(dialog).toHaveCount(0);
  });

  test("home keeps the weekly goal and the streak, and lets an admin pause it", async ({
    page,
    request,
  }) => {
    const auth = await registerUser(request, `home-rhythm-${randomUUID()}@example.com`);
    const workspace = await createWorkspace(request, auth.token, "Rhythm workspace");
    await authenticatePage(page, auth.token, { interfaceMode: "simple" });
    await page.goto("/home");
    const streak = page.getByTestId("home-streak");
    const goal = page.getByTestId("home-goal");
    await expect(streak.getByText("No streak yet", { exact: true })).toBeVisible();
    await expect(streak.getByText("Nothing scheduled this week", { exact: true })).toBeVisible();
    // A streak that has not begun has nothing to pause.
    await expect(streak.getByRole("button")).toHaveCount(0);

    // A typed goal has to be a usable number before it is saved.
    await goal.getByRole("button", { name: "Set a goal", exact: true }).click();
    const dialog = page.getByRole("dialog");
    await dialog.getByRole("radio", { name: "Another number", exact: true }).click();
    await dialog.getByLabel("Posts a week").fill("0");
    await dialog.getByRole("button", { name: "Save", exact: true }).click();
    await expect(dialog.getByText("Enter a whole number from 1 to 50.")).toBeVisible();
    await dialog.getByLabel("Posts a week").fill("2");
    await dialog.getByRole("button", { name: "Save", exact: true }).click();
    await expect(dialog).toBeHidden();
    await expect(goal.getByText("0 of 2 published this week", { exact: true })).toBeVisible();
    // The team had no posting times, so two that fit the goal now exist.
    const times = await request.get(`/api/v1/posting-schedules?workspace_id=${workspace.id}`, {
      headers: { Authorization: `Bearer ${auth.token}` },
    });
    expect(await times.json()).toHaveLength(2);

    // A post that reached one of its accounts counts for the week and starts the streak.
    const post = await createPublication(request, auth.token, workspace.id, "Sent post");
    const account = randomUUID();
    execute(`INSERT INTO social_accounts
      (id,workspace_id,slug,platform,account_id,account_username,access_token_encrypted,is_active)
      VALUES ('${account}','${workspace.id}','sent','bluesky','did:plc:sent','sent.test','',true)`);
    execute(
      `UPDATE publications SET status = 'published', actual_run_at = now() WHERE id = '${post.id}'`,
    );
    execute(`INSERT INTO renditions
      (id,publication_id,social_account_id,target_key,platform,profile,status)
      VALUES ('${randomUUID()}','${post.id}','${account}','default','bluesky','post','published')`);
    await page.reload();
    await expect(streak.getByText("1-week streak", { exact: true })).toBeVisible();
    await expect(streak).toHaveAttribute("data-state", "published");
    await expect(goal.getByText("1 of 2 published this week", { exact: true })).toBeVisible();
    await expect(goal.getByRole("progressbar")).toHaveAttribute("aria-valuenow", "1");

    // This week is done, so a pause protects the weeks after it, and can be taken back.
    await streak.getByRole("button", { name: "Pause streak", exact: true }).click();
    await dialog.getByRole("radio", { name: "2 weeks", exact: true }).click();
    await dialog.getByRole("button", { name: "Pause streak", exact: true }).click();
    await expect(dialog).toBeHidden();
    await expect(streak.getByText(/^Paused until /)).toBeVisible();
    await page.reload();
    await expect(streak.getByText(/^Paused until /)).toBeVisible();
    await streak.getByRole("button", { name: "Resume streak", exact: true }).click();
    await expect(streak.getByText(/^Paused until /)).toHaveCount(0);
    await expect(streak.getByRole("button", { name: "Pause streak", exact: true })).toBeVisible();
  });

  test("a failed post that can go out again is retried from home", async ({ page, request }) => {
    const auth = await registerUser(request, `home-retry-${randomUUID()}@example.com`);
    const workspace = await createWorkspace(request, auth.token, "Retry workspace");
    const post = await createPublication(request, auth.token, workspace.id, "Timed out post");
    execute(`UPDATE publications SET status = 'failed' WHERE id = '${post.id}'`);
    await authenticatePage(page, auth.token, { interfaceMode: "simple" });
    // A retryable outcome needs a provider attempt, which no test account can make: the failed
    // list answers with the created post plus two destinations in the API's own shape.
    const destination = (account: string, status: string, recovery: string) => ({
      id: `rendition-${account}`,
      platform: "bluesky",
      status,
      social_account_id: account,
      target_key: "post",
      error_retryable: recovery === "retry",
      error_message: status === "failed" ? "The platform did not answer in time" : "",
      delivery: {
        state: status === "failed" ? "failed" : "live",
        recovery_action: recovery,
        target_key: "post",
        current_attempt_id: `attempt-${account}`,
        current_attempt_number: 1,
        current_attempt_created_at: "2026-12-17T08:00:00Z",
      },
    });
    await page.route(/\/api\/v1\/publications\?.*activity_bucket=failed/, (route) =>
      route.fulfill({
        headers: { "X-Total-Count": "1" },
        json: [
          {
            ...post,
            status: "failed",
            renditions: [
              destination("account-a", "failed", "retry"),
              destination("account-b", "published", "none"),
            ],
          },
        ],
      }),
    );
    const retries: string[] = [];
    await page.route("**/api/v1/publications/*/renditions/*/retry**", async (route) => {
      const url = new URL(route.request().url());
      retries.push(`${route.request().method()} ${url.pathname}${url.search}`);
      await route.fulfill({ json: { job_id: "job-1" } });
    });

    await page.goto("/home");
    await page.getByRole("button", { name: "Skip the guide", exact: true }).click();
    const failed = page.getByTestId("home-failed");
    await expect(failed.getByText("The platform did not answer in time")).toBeVisible();
    await failed.getByRole("button", { name: "Retry", exact: true }).click();
    await expect(page.getByText("PostCC is sending this post again.")).toBeVisible();
    // Only the destination that failed is sent again.
    expect(retries).toEqual([
      `POST /api/v1/publications/${post.id}/renditions/account-a/retry?target_key=post`,
    ]);
  });
});

test.describe("navigation organization", () => {
  test("navigation starts with publishing destinations and remembers all features", async ({
    page,
    request,
  }) => {
    const auth = await registerUser(request, `simple-navigation-${randomUUID()}@example.com`);
    await createWorkspace(request, auth.token, "Simple navigation workspace");
    await authenticatePage(page, auth.token, { interfaceMode: "simple" });
    await page.goto("/publications");
    // Home, then each group's everyday pages: publish, create, engage, data, team, AI.
    const simpleLinks = [
      "Home",
      "Posts",
      "Accounts",
      "Media Library",
      "Ideas",
      "Inbox",
      "Analytics",
      "Members",
      "AI assistant",
    ];
    const workNavigation = page.getByTestId("sidebar-workspace-navigation");
    await expect(workNavigation.getByRole("link")).toHaveText(simpleLinks);
    // The short list tells its six groups apart by a rule and names none of them.
    await expect(workNavigation.getByTestId("sidebar-group-rule")).toHaveCount(6);
    await expect(workNavigation.getByText("Publish", { exact: true })).toHaveCount(0);
    const footerNavigation = page.getByTestId("sidebar-footer-navigation");
    await expect(footerNavigation.getByRole("link")).toHaveText(["Settings"]);
    // A Settings page with a row of its own is the one marked, not Settings.
    await workNavigation.getByRole("link", { name: "Members", exact: true }).click();
    await expect(page).toHaveURL(/\/settings\?tab=members/);
    await expect(
      workNavigation.getByRole("link", { name: "Members", exact: true }),
    ).toHaveAttribute("aria-current", "page");
    await expect(
      footerNavigation.getByRole("link", { name: "Settings", exact: true }),
    ).not.toHaveAttribute("aria-current", "page");
    await page.goto("/publications");

    // More features names the groups and lists every page of each.
    await page.getByRole("button", { name: "All features", exact: true }).click();
    await expect(workNavigation.getByTestId("sidebar-group-rule")).toHaveCount(0);
    await expect(workNavigation.getByRole("link").first()).toHaveText("Home");
    const publish = workNavigation.getByTestId("sidebar-group-publish");
    await expect(publish.getByText("Publish", { exact: true })).toBeVisible();
    await expect(publish.getByRole("link")).toHaveText([
      "Posts",
      "Calendar",
      "Accounts",
      "Posting schedule",
    ]);
    await expect(workNavigation.getByTestId("sidebar-group-ai").getByRole("link")).toHaveText([
      "AI assistant",
      "Automations",
    ]);
    // Calendar has its own row now, so Posts is marked only on the list.
    await publish.getByRole("link", { name: "Calendar", exact: true }).click();
    await expect(page).toHaveURL(/\/calendar/);
    await expect(publish.getByRole("link", { name: "Calendar", exact: true })).toHaveAttribute(
      "aria-current",
      "page",
    );
    await expect(publish.getByRole("link", { name: "Posts", exact: true })).not.toHaveAttribute(
      "aria-current",
      "page",
    );
    await page.reload();
    await expect(workNavigation.getByRole("link", { name: "Inbox", exact: true })).toBeVisible();

    await page.getByRole("button", { name: "Fewer features", exact: true }).click();
    await expect(workNavigation.getByRole("link")).toHaveText(simpleLinks);
    // Without a Calendar row, the calendar belongs to Posts again.
    await expect(workNavigation.getByRole("link", { name: "Posts", exact: true })).toHaveAttribute(
      "aria-current",
      "page",
    );
    // Pages under More features still open by address.
    await page.goto("/workflows");
    await expect(page).toHaveURL(/\/workflows/);
    await expect(workNavigation.getByRole("link")).toHaveText(simpleLinks);
  });

  test("navigation separates work, workspace management, and personal preferences", async ({
    page,
    request,
  }) => {
    const auth = await registerUser(request, `navigation-${randomUUID()}@example.com`);
    await createWorkspace(request, auth.token, "Navigation workspace");
    await authenticatePage(page, auth.token);
    const errors: string[] = [];
    page.on("pageerror", (error) => errors.push(error.message));
    await page.goto("/publications");
    const workNavigation = page.getByTestId("sidebar-workspace-navigation");
    for (const name of [
      "Posts",
      "Accounts",
      "Inbox",
      "Analytics",
      "Ideas",
      "Studio",
      "Media Library",
      "Automations",
    ]) {
      await expect(workNavigation.getByRole("link", { name, exact: true })).toBeVisible();
    }
    const footerNavigation = page.getByTestId("sidebar-footer-navigation");
    await expect(footerNavigation.getByRole("link")).toHaveText(["Settings"]);
    await expect(page.getByTestId("sidebar-new-post")).toHaveAccessibleName("New post");
    await page.getByTestId("profile-menu-trigger").click();
    await expect(
      page.getByRole("menuitem", { name: "Profile settings", exact: true }),
    ).toBeVisible();
    await expect(
      page.getByRole("menuitem", { name: "Profile & security", exact: true }),
    ).toHaveCount(0);
    await expect(page.getByRole("menuitem", { name: "Preferences", exact: true })).toBeVisible();
    // The visible shortcut is part of the menu item's accessible name.
    await expect(page.getByRole("menuitem", { name: /^Send feedback\b/ })).toBeVisible();
    await expect(page.getByRole("menuitem", { name: "Editors", exact: true })).toHaveCount(0);
    await page.getByRole("menuitem", { name: "Preferences", exact: true }).click();
    const dialog = page.getByRole("dialog", { name: "Preferences", exact: true });
    await expect(dialog).toBeVisible();
    await expect(dialog.getByText("Language", { exact: true })).toBeVisible();
    await expect(dialog.getByText("Usage data sharing", { exact: true })).toBeVisible();
    const sounds = dialog.getByRole("checkbox", { name: "Interface sounds" });
    const checked = await sounds.getAttribute("aria-checked");
    await sounds.click();
    await expect(sounds).toHaveAttribute("aria-checked", checked === "true" ? "false" : "true");
    await page.keyboard.press("Escape");
    await page.getByTestId("workspace-menu-trigger").click();
    await expect(
      page.getByRole("menuitem", { name: "Connected accounts", exact: true }),
    ).toHaveCount(0);
    await page.keyboard.press("Escape");
    await workNavigation.getByRole("link", { name: "Accounts", exact: true }).click();
    await expect(page).toHaveURL(/\/accounts$/);
    // URLs shaped like navigation labels open the route that owns them.
    await page.goto("/posts");
    await expect(page).toHaveURL(/\/publications$/);
    await page
      .getByRole("navigation", { name: "Post view" })
      .getByRole("link", { name: "Calendar", exact: true })
      .click();
    await expect(page).toHaveURL(/\/calendar$/);
    // Calendar has a row of its own here, so Posts opens the list and Calendar the calendar.
    await page.goto("/media");
    await workNavigation.getByRole("link", { name: "Posts", exact: true }).click();
    await expect(page).toHaveURL(/\/publications$/);
    await workNavigation.getByRole("link", { name: "Calendar", exact: true }).click();
    await expect(page).toHaveURL(/\/calendar$/);
    await page.reload();
    await page
      .getByRole("navigation", { name: "Post view" })
      .getByRole("link", { name: "List", exact: true })
      .click();
    await expect(page).toHaveURL(/\/publications$/);
    const collapse = page.getByRole("button", {
      name: "Toggle sidebar",
      exact: true,
    });
    await collapse.focus();
    await page.keyboard.press("Enter");
    for (const name of ["Posts", "Inbox", "Analytics", "Media Library"]) {
      await expect(workNavigation.getByRole("link", { name, exact: true })).toBeVisible();
    }
    await workNavigation.getByRole("link", { name: "Media Library", exact: true }).focus();
    await page.keyboard.press("Enter");
    await expect(page).toHaveURL(/\/media$/);
    expect(errors).toEqual([]);
  });
});

test.describe("not found", () => {
  const missingPath = "/route-that-openpost-does-not-have";

  function isExpectedMissingRouteError(message: string, locationURL = ""): boolean {
    if (message.includes(`Not found: ${missingPath}`)) return true;
    if (!message.includes("status of 404") || !locationURL) return false;
    try {
      return new URL(locationURL).pathname === missingPath;
    } catch {
      return false;
    }
  }

  function captureBrowserErrors(page: Page) {
    const errors: string[] = [];
    page.on("console", (message: ConsoleMessage) => {
      if (
        message.type() === "error" &&
        !isExpectedMissingRouteError(message.text(), message.location().url)
      ) {
        errors.push(message.text());
      }
    });
    page.on("pageerror", (error: Error) => {
      if (!isExpectedMissingRouteError(error.message)) errors.push(error.message);
    });
    return errors;
  }

  test("New post on the recovery page opens a new post", async ({ page, request }) => {
    const auth = await registerUser(request, `not-found-${randomUUID()}@example.com`);
    await createWorkspace(request, auth.token, "Lost and found");
    await authenticatePage(page, auth.token, { interfaceMode: "simple" });
    await page.goto(missingPath);
    await page.getByTestId("app-error-page").getByRole("link", { name: "New post" }).click();
    await expect(page.getByTestId("simple-composer")).toBeVisible();
  });

  test("unknown documents return 404 with a complete recovery page", async ({ page, request }) => {
    const errors = captureBrowserErrors(page);
    const response = await page.goto(missingPath);

    expect(response?.status()).toBe(404);
    await expect(page.getByTestId("app-error-page")).toBeVisible();
    await expect(page.getByRole("heading", { name: "Page not found" })).toBeFocused();
    await expectNoSeriousAccessibilityViolations(page);
    await expect(page.getByRole("link", { name: "PostCC home" })).toBeVisible();
    await expect(page.getByRole("link", { name: "New post" })).toBeVisible();
    await expect(page.getByRole("link", { name: "Posts" })).toBeVisible();
    await expect(page.getByRole("link", { name: "Calendar" })).toBeVisible();
    await expect(page.getByRole("link", { name: "Media" })).toBeVisible();
    await expect(page.getByRole("link", { name: "Documentation" })).toHaveAttribute(
      "href",
      "https://getpostcc.com/help/",
    );
    await expect(page.getByRole("link", { name: "Contact support" })).toHaveCount(0);

    const reload = await page.reload();
    expect(reload?.status()).toBe(404);
    await expect(page.getByRole("heading", { name: "Page not found" })).toBeFocused();

    expect((await request.get("/publications/example")).status()).toBe(200);
    expect((await request.get("/calendar-export")).status()).toBe(404);
    for (const retiredPath of [
      // /accounts and /studio are first-class destinations now, not retired paths.
      "/accounts/setup",
      "/activity",
      "/engagement",
      "/messages",
      "/notifications",
      "/video-studio",
    ]) {
      expect((await request.get(retiredPath)).status(), retiredPath).toBe(404);
    }
    expect(errors).toEqual([]);
  });
});

test.describe("chunk recovery navigation", () => {
  test.use({ serviceWorkers: "block" });

  test("a persistent route import failure stops at a visible error", async ({ page }) => {
    test.setTimeout(60_000);
    await page.setViewportSize({ width: 390, height: 844 });
    await page.emulateMedia({ colorScheme: "dark", reducedMotion: "reduce" });
    await page.goto("/login");
    await expect(page.getByRole("heading", { name: "Sign in" })).toBeVisible();

    let failedAsset = "";
    let failures = 0;
    let forgotNavigationCount = 0;
    let lastFailedNavigation = 0;
    await page.route("**/forgot-password", async (route) => {
      if (route.request().isNavigationRequest()) forgotNavigationCount++;
      await route.continue();
    });
    await page.route("**/_app/immutable/nodes/*.js", async (route) => {
      const pathname = new URL(route.request().url()).pathname;
      if (
        forgotNavigationCount > lastFailedNavigation &&
        (!failedAsset || failedAsset === pathname)
      ) {
        failedAsset = pathname;
        failures++;
        lastFailedNavigation = forgotNavigationCount;
        await route.abort("failed");
        return;
      }
      await route.continue();
    });

    await page.goto("/forgot-password");
    await expect.poll(() => failures, { timeout: 15_000 }).toBe(4);
    await expect(
      page.getByRole("heading", { name: /^(PostCC could not show this page|Internal Error)$/ }),
    ).toBeVisible({ timeout: 30_000 });
    expect(forgotNavigationCount).toBe(4);
  });
});

test.describe("load recovery", () => {
  test("a first script lost on the way is fetched again", async ({ page }) => {
    let lost = 0;
    await page.route("**/_app/immutable/entry/start.*", (route) =>
      lost++ === 0 ? route.abort("connectionreset") : route.continue(),
    );
    await page.goto("/login");
    await expect(page.getByLabel("Email", { exact: true })).toBeVisible();
    expect(lost).toBe(2);
    // A later failure gets its own second chance.
    expect(await page.evaluate(() => sessionStorage.getItem("postcc-entry-retried"))).toBeNull();
  });

  test("a page whose first script never arrives says so instead of staying blank", async ({
    page,
  }) => {
    let offline = true;
    let attempts = 0;
    await page.route("**/_app/immutable/entry/start.*", (route) => {
      if (!offline) return route.continue();
      attempts++;
      return route.abort("connectionreset");
    });
    await page.goto("/login");
    const failure = page.getByTestId("app-entry-error");
    await expect(failure).toContainText("This page did not finish loading.");
    expect(attempts).toBe(2);
    offline = false;
    await failure.getByRole("button", { name: "Try again" }).click();
    await expect(page.getByLabel("Email", { exact: true })).toBeVisible();
  });

  test("accepted invitations retry workspace refresh without consuming the token again", async ({
    page,
    request,
  }) => {
    const unique = Date.now().toString(36);
    const auth = await registerUser(request, `invite-refresh-recovery-${unique}@example.com`);
    const workspace = (await createWorkspace(
      request,
      auth.token,
      "Invite Refresh Recovery E2E",
    )) as {
      id: string;
    };
    await authenticatePage(page, auth.token);

    // Invitation refresh goes through app bootstrap, not the workspaces list.
    // The initial page-load bootstrap carries no preference and must pass;
    // only the refresh (preferred_workspace_id set) fails until retried.
    // Both the initial attempt and its one automatic retry fail so the error
    // surfaces instead of being absorbed.
    let allowWorkspaceRefresh = false;
    await page.route("**/api/v1/app/bootstrap?**", async (route) => {
      const preferred = new URL(route.request().url()).searchParams.get("preferred_workspace_id");
      if (!preferred || allowWorkspaceRefresh) {
        await route.continue();
        return;
      }
      await route.fulfill({
        status: 503,
        contentType: "application/problem+json",
        json: { title: "Unavailable", status: 503 },
      });
    });

    let acceptanceRequests = 0;
    await page.route("**/api/v1/workspace-invitations/accept", async (route) => {
      acceptanceRequests++;
      await route.fulfill({
        contentType: "application/json",
        json: {
          workspace_id: workspace.id,
          workspace_name: "Invite Refresh Recovery E2E",
          role: "editor",
          accepted: true,
        },
      });
    });

    await page.goto("/invite?token=consumed-token");

    await expect(
      page.getByRole("heading", { level: 1, name: "You joined Invite Refresh Recovery E2E" }),
    ).toBeVisible();
    await expect(page.getByTestId("invite-error")).toHaveCount(0);
    const refreshError = page.getByTestId("invite-workspace-refresh-error");
    await expect(refreshError).toBeVisible();
    await expect(page.getByRole("link", { name: "Open workspace" })).toHaveCount(0);

    allowWorkspaceRefresh = true;
    await refreshError.getByRole("button", { name: "Try again" }).click();

    await expect(refreshError).toHaveCount(0);
    await expect(page.getByRole("link", { name: "Open workspace" })).toBeVisible();
    expect(acceptanceRequests).toBe(1);
  });
});

test.describe("notifications read state", () => {
  test("notification status, count and filters agree after reading and reload", async ({
    page,
    request,
  }) => {
    const email = `notification-state-${randomUUID()}@example.com`;
    const { token } = await registerUser(request, email);
    const workspace = await createWorkspace(request, token, "Audit notification state");
    const notificationID = randomUUID();
    // Seed a stored event, without triggering a provider or external delivery.
    execute(`INSERT INTO user_notifications (id, user_id, workspace_id, type, title, body, created_at)
       SELECT '${notificationID}', id, '${workspace.id}', 'post_published', 'Audit read state', 'Synthetic stored notification.', now()
       FROM users WHERE email = '${email}';`);
    await authenticatePage(page, token);
    const errors: string[] = [];
    page.on("pageerror", (error) => errors.push(error.message));
    await page.goto("/inbox/notifications");
    const inbox = page.getByRole("region", { name: "Notifications", exact: true });
    const bell = page.getByTestId("app-sidebar").getByTestId("sidebar-notifications");
    const row = page.locator(`[data-notification-id="${notificationID}"]`);
    const filters = inbox.getByRole("tablist", { name: "Filter notifications by read status" });
    // The Unread tab carries the unread count and is the default filter.
    const unreadTab = filters.getByRole("tab", { name: /^Unread/ });
    await expect(row).toBeVisible();
    await expect(unreadTab).toHaveAccessibleName("Unread 1");
    await expect(unreadTab).toHaveAttribute("aria-selected", "true");
    await expect(bell).toHaveAccessibleName("Notifications, 1 unread");
    await expect(row).toHaveAttribute("data-unread", "true");
    await row.getByRole("button", { name: "Mark as read", exact: true }).focus();
    await page.keyboard.press("Enter");
    await expect(unreadTab).toHaveAccessibleName("Unread");
    await expect(bell).toHaveAccessibleName("Notifications, 0 unread");
    await expect(page.getByRole("button", { name: "Mark all read", exact: true })).toBeDisabled();
    await expect(row).toBeHidden();
    await expect(unreadTab).toBeFocused();
    await expect(
      page.getByRole("heading", { name: "No notifications match this filter" }),
    ).toBeVisible();
    await filters.getByRole("tab", { name: "Read", exact: true }).click();
    await expect(row).toHaveAttribute("data-unread", "false");

    await page.evaluate((value) => localStorage.setItem("mode-watcher-mode", value), "light");
    await page.emulateMedia({ colorScheme: "light", reducedMotion: "reduce" });
    await page.setViewportSize({ width: 1440, height: 900 });
    await page.reload();
    await expect(page.locator("html")).not.toHaveClass(/dark/);
    await expect(unreadTab).toHaveAttribute("aria-selected", "true");
    await expect(row).toBeHidden();
    await expect(unreadTab).toHaveAccessibleName("Unread");
    await expect(bell).toHaveAccessibleName("Notifications, 0 unread");
    await filters.getByRole("tab", { name: "Read", exact: true }).click();
    await expect(row).toBeVisible();
    await filters.getByRole("tab", { name: "All", exact: true }).click();
    await expect(row).toHaveAttribute("data-unread", "false");
    expect(errors).toEqual([]);
  });
});

test.describe("workspace switcher", () => {
  // The create-flow half of this selection race was fixed by decoupling workspace
  // selection from dialog mount state in create-workspace-dialog.svelte (the
  // selection guard now checks only the actor identity, so bootstrap-invalidation
  // remounts mid-flight no longer abort selection). Re-enabled to prove it end to end.
  test.describe("in the creator's time zone", () => {
    // New workspaces schedule in the creator's own time zone, not UTC.
    test.use({ timezoneId: "Asia/Shanghai" });
    test("workspace switcher creates and selects a workspace", async ({ page, request }) => {
      const pageErrors: string[] = [];
      page.on("pageerror", (error) => pageErrors.push(error.message));
      const unique = Date.now().toString(36);
      const email = `workspace-create-${unique}@example.com`;
      const firstName = `Personal ${unique}`;
      const newName = `Project ${unique}`;

      const auth = await registerUser(request, email);
      await createWorkspace(request, auth.token, firstName);

      await authenticatePage(page, auth.token);
      await page.goto("/");

      const workspaceButton = page
        .getByRole("button", { name: new RegExp(`${firstName}|${newName}`) })
        .first();
      await expect(workspaceButton).toBeVisible();
      await page.reload();
      await expect(workspaceButton).toContainText(firstName);

      await workspaceButton.click();
      await page.getByRole("menuitem", { name: "Create workspace" }).click();

      const dialog = page.getByRole("dialog");
      await expect(dialog.getByRole("heading", { name: "Create workspace" })).toBeVisible();
      await dialog.getByLabel("Workspace name").fill(newName);

      const createResponse = page.waitForResponse((response) => {
        const url = new URL(response.url());
        return url.pathname === "/api/v1/workspaces" && response.request().method() === "POST";
      });
      await dialog.getByRole("button", { name: "Create workspace" }).click();
      expect((await createResponse).ok()).toBe(true);
      expect(execute(`SELECT timezone FROM workspaces WHERE name = '${newName}'`)).toBe(
        "Asia/Shanghai",
      );

      await expect(dialog).toBeHidden();
      await expect(workspaceButton).toContainText(newName);

      await workspaceButton.click();
      await expect(page.getByRole("menuitem", { name: new RegExp(newName) })).toBeVisible();
      await page.getByRole("menuitem", { name: new RegExp(firstName) }).click();
      await expect(workspaceButton).toContainText(firstName);
      await page
        .getByTestId("sidebar-workspace-navigation")
        .getByRole("link", { name: "Inbox", exact: true })
        .click();
      await expect(page).toHaveURL(/\/inbox\/engagement/);
      await expect(
        page.getByRole("heading", { name: "No comments or replies yet", exact: true }),
      ).toBeVisible();
      await workspaceButton.click();
      await expect(page.getByRole("menuitem", { name: new RegExp(newName) })).toBeVisible();
      await page.getByRole("menuitem", { name: new RegExp(newName) }).click();
      await expect(workspaceButton).toContainText(newName);
      await page.reload();
      await expect(workspaceButton).toContainText(newName);
      await workspaceButton.click();
      await expect(page.getByRole("menuitem", { name: new RegExp(firstName) })).toBeVisible();
      await expect(page.getByRole("menuitem", { name: new RegExp(newName) })).toBeVisible();
      await page.keyboard.press("Escape");

      await page.evaluate((value) => localStorage.setItem("mode-watcher-mode", value), "light");
      await page.emulateMedia({ colorScheme: "light", reducedMotion: "reduce" });
      await page.setViewportSize({ width: 1440, height: 900 });
      await page.reload();
      await expect(page.locator("html")).not.toHaveClass(/dark/);
      const trigger = workspaceButton;
      await expect(trigger).toBeVisible();
      await trigger.focus();
      await page.keyboard.press("Enter");

      await expect(page.getByRole("menuitem", { name: new RegExp(firstName) })).toBeVisible();
      const createdItem = page.getByRole("menuitem", { name: new RegExp(newName) });
      await expect(createdItem).toBeVisible();
      await page.keyboard.press("Home");
      await page.keyboard.press("ArrowDown");

      await expect(createdItem).toBeFocused();
      await expect(createdItem).toBeFocused();
      await page.keyboard.press("Escape");
      await expect(page.getByRole("menu")).toBeHidden();
      await expect(trigger).toBeFocused();
      expect(pageErrors).toEqual([]);
    });
  });

  test("dirty composer workspace switches can stay, save to the origin, or discard", async ({
    page,
    request,
  }) => {
    const unique = Date.now().toString(36);
    const auth = await registerUser(request, `workspace-composer-${unique}@example.com`);
    const first = (await createWorkspace(request, auth.token, `Origin ${unique}`)) as {
      id: string;
      name: string;
    };
    const second = (await createWorkspace(request, auth.token, `Target ${unique}`)) as {
      id: string;
      name: string;
    };

    await authenticatePage(page, auth.token);
    await page.addInitScript((workspace) => {
      localStorage.setItem("openpost_current_workspace", JSON.stringify(workspace));
    }, first);

    const draftWrites: Array<{ workspace_id?: string; source_text?: string }> = [];
    let draftAttempt = 0;
    let releaseDraftResponse!: () => void;
    const draftResponseGate = new Promise<void>((resolveDraft) => {
      releaseDraftResponse = resolveDraft;
    });
    await page.route("**/api/v1/publications", async (route) => {
      if (route.request().method() !== "POST") {
        await route.continue();
        return;
      }
      draftAttempt += 1;
      draftWrites.push(
        route.request().postDataJSON() as {
          workspace_id?: string;
          source_text?: string;
        },
      );
      if (draftAttempt === 1) {
        await draftResponseGate;
        await route.fulfill({
          status: 503,
          contentType: "application/problem+json",
          json: {
            title: "Draft unavailable",
            status: 503,
            detail: "Temporary save failure",
          },
        });
        return;
      }
      await route.fulfill({
        contentType: "application/json",
        json: {
          id: "workspace-switch-publication",
          workspace_id: route.request().postDataJSON()?.workspace_id,
          revision: 1,
          title: "",
          content_profile: "short_text",
          source_text: route.request().postDataJSON()?.source_text ?? "",
          status: "draft",
          renditions: [],
        },
      });
    });

    await page.goto("/");
    const composer = page.getByTestId("text-thread-composer-shell");
    const textarea = composer.getByRole("textbox", { name: "Post text" });
    await expect(textarea).toBeVisible();
    const workspaceButton = page
      .getByRole("button", { name: new RegExp(`${first.name}|${second.name}`) })
      .first();
    await expect(workspaceButton).toContainText(first.name);

    await textarea.fill("Keep this exact draft");
    await workspaceButton.click();
    await page.getByRole("menuitem", { name: new RegExp(second.name) }).click();
    const switchDialog = page.getByTestId("composer-workspace-switch-dialog");
    await expect(switchDialog).toBeVisible();
    await expect(switchDialog).toContainText(second.name);
    await switchDialog.getByRole("button", { name: "Stay here" }).click();
    await expect(switchDialog).toBeHidden();
    await expect(workspaceButton).toContainText(first.name);
    await expectPostText(textarea, "Keep this exact draft");
    await textarea.fill("Keep this exact draft after staying");

    await workspaceButton.click();
    await page.getByRole("menuitem", { name: new RegExp(second.name) }).click();
    await switchDialog.getByRole("button", { name: "Save draft" }).click();
    releaseDraftResponse();
    await expect(switchDialog).toBeVisible();
    // A 5xx problem detail is internal; the dialog names what failed and what to do.
    await expect(switchDialog.getByRole("alert")).toHaveText(
      "The draft was not saved. PostCC had a problem. Try again in a moment.",
    );
    await expect(workspaceButton).toContainText(first.name);
    await expectPostText(textarea, "Keep this exact draft after staying");
    await switchDialog.getByRole("button", { name: "Save draft" }).click();
    await expect(switchDialog).toBeHidden();
    await expect(workspaceButton).toContainText(second.name);
    await expectPostText(textarea, "");
    expect(draftWrites).toHaveLength(2);
    for (const draftWrite of draftWrites) {
      expect(draftWrite).toEqual(
        expect.objectContaining({
          workspace_id: first.id,
          source_text: "Keep this exact draft after staying",
        }),
      );
    }
    await expect(page).toHaveURL(/\/$/);

    await textarea.fill("Discard only after confirmation");
    await workspaceButton.click();
    await page.getByRole("menuitem", { name: new RegExp(first.name) }).click();
    await expect(switchDialog).toBeVisible();
    await switchDialog.getByRole("button", { name: "Discard and switch" }).click();
    await expect(switchDialog).toBeHidden();
    await expect(workspaceButton).toContainText(first.name);
    await expectPostText(textarea, "");
    expect(draftWrites).toHaveLength(2);
  });
});

test.describe("locale", () => {
  test.use({ locale: "ru-RU" });

  test("a saved language takes precedence over the browser language", async ({
    page,
    context,
    baseURL,
  }) => {
    await context.addCookies([{ name: "PARAGLIDE_LOCALE", value: "pl", url: baseURL! }]);
    await page.goto("/login");
    await expect(page.getByRole("heading", { name: "Zaloguj się", exact: true })).toBeVisible({
      timeout: 30_000,
    });
    await expect(page.locator("html")).toHaveAttribute("lang", "pl");
  });
});

test.describe("diagnostics isolation", () => {
  test("browser test servers disable external diagnostics", async ({ request }) => {
    const response = await request.get("/api/v1/diagnostics/public-config");
    expect(response.ok()).toBe(true);
    expect(await response.json()).toMatchObject({ enabled: false });
  });
});
