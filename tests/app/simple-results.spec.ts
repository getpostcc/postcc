import { randomUUID } from "node:crypto";
import { expect, test, type Page } from "@playwright/test";
import { execute } from "./database";
import { authenticatePage, createPublication, createWorkspace, registerUser } from "./helpers";

// One published Bluesky post whose views and likes were read, but not its comments.
async function workspaceWithResults(
  request: Parameters<typeof registerUser>[0],
  title = "Behind the scenes of our launch",
) {
  const { token } = await registerUser(request, `results-${randomUUID()}@example.com`);
  const workspace = await createWorkspace(request, token, "Results studio");
  const publication = await createPublication(request, token, workspace.id, title);
  const account = randomUUID();
  const rendition = randomUUID();
  execute(`INSERT INTO social_accounts (id,workspace_id,slug,platform,account_id,account_username,access_token_encrypted,is_active)
    VALUES ('${account}','${workspace.id}','studio','bluesky','${account}','studio.bsky.social','\\x00',true);
    UPDATE publications SET status='published',actual_run_at=now()-interval '1 hour' WHERE id='${publication.id}';
    INSERT INTO renditions (id,publication_id,social_account_id,target_key,platform,profile,status,body)
    VALUES ('${rendition}','${publication.id}','${account}','post','bluesky','short_text','published','${title}');
    INSERT INTO analytics_sync_states (id,workspace_id,subject_type,subject_id,social_account_id,platform,status,metrics_json,last_success_at)
    VALUES ('rendition:${rendition}','${workspace.id}','rendition','${rendition}','${account}','bluesky','ok','{"views":1840,"likes":42}',now());`);
  // The same post also went to a second account; it still counts as one post.
  const second = randomUUID();
  execute(`INSERT INTO social_accounts (id,workspace_id,slug,platform,account_id,account_username,access_token_encrypted,is_active)
    VALUES ('${second}','${workspace.id}','studio-two','mastodon','${second}','studio@example.social','\\x00',true);
    INSERT INTO renditions (id,publication_id,social_account_id,target_key,platform,profile,status,body)
    VALUES ('${randomUUID()}','${publication.id}','${second}','post','mastodon','short_text','published','${title}');`);
  return { token, workspace, account, title };
}

async function featuresOn(page: Page, workspaceId: string, accountId: string, on: string[]) {
  await page.route("**/api/v1/account-features?**", (route) =>
    route.fulfill({
      json: ["analytics", "engagement"].map((feature) => ({
        workspace_id: workspaceId,
        social_account_id: accountId,
        platform: "bluesky",
        feature,
        supported: true,
        availability: "available",
        reason_code: "",
        stored_exists: true,
        stored_enabled: on.includes(feature),
        effective_enabled: on.includes(feature),
      })),
    }),
  );
}

test("the short navigation opens Analytics and the Inbox of an account that collects them", async ({
  page,
  request,
}) => {
  const { token, workspace, account, title } = await workspaceWithResults(request);
  await authenticatePage(page, token, { interfaceMode: "simple" });
  await featuresOn(page, workspace.id, account, ["analytics", "engagement"]);
  const periods: string[] = [];
  page.on("request", (sent) => {
    const url = new URL(sent.url());
    if (url.pathname.endsWith("/api/v1/analytics"))
      periods.push(url.searchParams.get("from") ? "before" : `${url.searchParams.get("days")}`);
  });
  await page.setViewportSize({ width: 1280, height: 900 });
  await page.goto(`/home?workspace=${workspace.id}`);
  const sidebar = page.locator('[data-sidebar="sidebar"]');
  const results = sidebar.getByRole("link", { name: "Analytics", exact: true });
  await expect(results).toBeVisible();
  await expect(sidebar.getByRole("link", { name: /^Inbox\b/ })).toBeVisible();

  await results.click();
  const page_ = page.getByTestId("simple-results");
  await expect(page_).toBeVisible();
  await expect(page.getByTestId("results-total-visibility")).toContainText("1.8K");
  await expect(page.getByTestId("results-total-published")).toContainText("1");
  // The same post is listed once for each account; this is the Bluesky one.
  const row = page
    .getByTestId("results-posts")
    .getByRole("row", { name: new RegExp(title) })
    .filter({ hasText: "1.8K" });
  // Views and likes were reported; comments were not, so they read as a dash.
  await expect(row.getByRole("cell")).toHaveText([new RegExp(title), /\S/, "1.8K", "42", "—"]);
  await expect(page.getByRole("button", { name: "Export", exact: true })).toBeVisible();
  expect(periods).toEqual(expect.arrayContaining(["30", "before"]));

  await page.getByRole("button", { name: "Period", exact: true }).click();
  await page.getByRole("option", { name: "Last 7 days" }).click();
  await expect.poll(() => periods).toContain("7");
  await expect(row).toBeVisible();
});

// YouTube's rules do not allow ranking its numbers, so the list goes by date:
// here the newest post has the fewest views and the oldest one the most.
test("Analytics lists posts by date, not by views, with a YouTube video among them", async ({
  page,
  request,
}) => {
  const { token } = await registerUser(request, `newest-${randomUUID()}@example.com`);
  const workspace = await createWorkspace(request, token, "Newest first studio");
  const posts = [
    { title: "Newest Bluesky post", platform: "bluesky", hours: 1, views: 12 },
    { title: "YouTube video", platform: "youtube", hours: 2, views: 9000 },
    { title: "Oldest Bluesky post", platform: "bluesky", hours: 3, views: 95000 },
  ];
  const accounts = { bluesky: randomUUID(), youtube: randomUUID() } as Record<string, string>;
  for (const [platform, account] of Object.entries(accounts))
    execute(`INSERT INTO social_accounts (id,workspace_id,slug,platform,account_id,account_username,access_token_encrypted,is_active)
      VALUES ('${account}','${workspace.id}','${platform}','${platform}','${account}','${platform} studio','\\x00',true);`);
  for (const post of posts) {
    const publication = await createPublication(request, token, workspace.id, post.title);
    const rendition = randomUUID();
    execute(`UPDATE publications SET status='published',actual_run_at=now()-interval '${post.hours} hours' WHERE id='${publication.id}';
      INSERT INTO renditions (id,publication_id,social_account_id,target_key,platform,profile,status,body)
      VALUES ('${rendition}','${publication.id}','${accounts[post.platform]}','post','${post.platform}','short_text','published','${post.title}');
      INSERT INTO analytics_sync_states (id,workspace_id,subject_type,subject_id,social_account_id,platform,status,metrics_json,last_success_at)
      VALUES ('rendition:${rendition}','${workspace.id}','rendition','${rendition}','${accounts[post.platform]}','${post.platform}','ok','{"views":${post.views}}',now());`);
  }
  await authenticatePage(page, token, { interfaceMode: "simple" });
  await featuresOn(page, workspace.id, accounts.bluesky, ["analytics"]);
  await page.goto(`/analytics?workspace=${workspace.id}`);

  const table = page.getByTestId("results-posts");
  await expect(table.getByRole("link")).toHaveText(posts.map((post) => post.title));
  await expect(table.getByRole("row", { name: /YouTube video/ })).toContainText("9K");
});

test.describe("phone", () => {
  test.use({ viewport: { width: 390, height: 844 }, reducedMotion: "reduce" });

  test("a post titled with a long web address keeps its numbers on screen", async ({
    page,
    request,
  }) => {
    const { token, workspace, account } = await workspaceWithResults(
      request,
      "Launch notes www.example-studio.com/devlog/launch-week-behind-the-scenes",
    );
    await authenticatePage(page, token, { interfaceMode: "simple" });
    await featuresOn(page, workspace.id, account, ["analytics"]);
    await page.goto(`/analytics?workspace=${workspace.id}`);
    const table = page.getByTestId("results-posts");
    await expect(table.getByRole("row")).toHaveCount(3);
    // The table sits in a box that could scroll sideways; nothing should make it.
    expect(
      await table.evaluate((element) => {
        const box = element.parentElement as HTMLElement;
        return box.scrollWidth - box.clientWidth;
      }),
    ).toBeLessThanOrEqual(0);
  });

  test("Comments takes Media's place on the bar, and without either they stay hidden", async ({
    page,
    request,
  }) => {
    const { token, workspace, account } = await workspaceWithResults(request);
    await authenticatePage(page, token, { interfaceMode: "simple" });
    await featuresOn(page, workspace.id, account, ["engagement"]);
    await page.goto(`/home?workspace=${workspace.id}`);
    const bar = page.getByRole("navigation", { name: "Primary navigation" });
    await expect(bar.getByRole("listitem")).toHaveText(["Home", "Posts", "New", "Inbox", "More"]);
    await bar.getByRole("button", { name: "More", exact: true }).click();
    const menu = page.getByRole("menu");
    await expect(menu.getByRole("menuitem", { name: "Media Library", exact: true })).toBeVisible();
    // Analytics keeps its place in the menu while it is off for every account.
    await expect(menu.getByRole("menuitem", { name: "Analytics", exact: true })).toBeVisible();
  });
});

test("the simple Inbox lists what is waiting and sets a comment aside", async ({
  page,
  request,
}) => {
  const auth = await registerUser(request, `comments-${randomUUID()}@example.com`);
  const workspace = await createWorkspace(request, auth.token, "Comments studio");
  const account = randomUUID();
  const question = randomUUID();
  execute(`
    INSERT INTO social_accounts(id,workspace_id,slug,platform,account_id,account_username,access_token_encrypted,is_active) VALUES('${account}','${workspace.id}','${account}','bluesky','did:plc:simple','simple.bsky.social','\\x00',true);
    INSERT INTO account_features(social_account_id,workspace_id,feature,enabled,decided_at) VALUES('${account}','${workspace.id}','engagement',true,CURRENT_TIMESTAMP);
    INSERT INTO engagement_items(id,workspace_id,social_account_id,platform,remote_id,kind,body,author_name,can_reply,last_seen_at) VALUES
      ('${question}','${workspace.id}','${account}','bluesky','${question}','comment','Does this work with Threads too?','Marta',true,CURRENT_TIMESTAMP);
  `);
  await authenticatePage(page, auth.token, { interfaceMode: "simple" });
  await page.route("**/api/v1/engagement/refresh", (route) =>
    route.fulfill({ json: { status: "queued", queued: 0, job_ids: [] } }),
  );
  await page.setViewportSize({ width: 1280, height: 900 });
  await page.goto(`/home?workspace=${workspace.id}`);
  const sidebar = page.locator('[data-sidebar="sidebar"]');
  // The unread count rides on the link.
  await sidebar.getByRole("link", { name: /^Inbox\b/ }).click();

  await expect(page.getByRole("heading", { level: 1, name: "Inbox" })).toBeVisible();
  await expect(page.getByRole("link", { name: "Messages", exact: true })).toHaveCount(0);
  // Only comments here: no people search, and the search box says so.
  await expect(page.getByTestId("inbox-find-people")).toHaveCount(0);
  await expect(page.getByRole("searchbox", { name: "Search comments" })).toBeVisible();
  // The comment is on a post PostCC did not send, and its heading says so.
  await expect(page.getByRole("region", { name: "A post not sent from PostCC" })).toBeVisible();
  const row = page.locator(`[data-engagement-id="${question}"]`);
  await expect(row).toContainText("Does this work with Threads too?");
  await expect(row.getByRole("button", { name: "Reply", exact: true })).toBeVisible();
  await expect(row.getByRole("button", { name: "Flag for follow-up", exact: true })).toHaveCount(0);
  await row.getByRole("button", { name: "Ignore", exact: true }).click();
  await expect(row).toHaveCount(0);
  await expect(page.getByText("You're all caught up")).toBeVisible();
});

test("Home shows recent results and the comments to answer, one tap from the reply", async ({
  page,
  request,
}) => {
  const { token, workspace, account, title } = await workspaceWithResults(request);
  const question = randomUUID();
  execute(`
    INSERT INTO account_features(social_account_id,workspace_id,feature,enabled,decided_at) VALUES
      ('${account}','${workspace.id}','analytics',true,CURRENT_TIMESTAMP),
      ('${account}','${workspace.id}','engagement',true,CURRENT_TIMESTAMP);
    INSERT INTO engagement_items(id,workspace_id,social_account_id,platform,remote_id,kind,body,author_name,can_reply,last_seen_at) VALUES
      ('${question}','${workspace.id}','${account}','bluesky','${question}','comment','When is the next drop?','Marta',true,CURRENT_TIMESTAMP);
  `);
  await authenticatePage(page, token, { interfaceMode: "simple" });
  await page.setViewportSize({ width: 1280, height: 900 });
  await page.goto(`/home?workspace=${workspace.id}`);

  const results = page.getByTestId("home-results");
  await expect(results.getByRole("listitem")).toHaveCount(1);
  await expect(results.getByRole("listitem")).toContainText(title);
  // Comments were not reported for this post, so they read as a dash.
  await expect(results.getByRole("listitem")).toContainText("1.8K views · 42 likes · — comments");

  const comments = page.getByTestId("home-comments");
  await expect(comments.getByRole("listitem")).toHaveCount(1);
  await expect(comments).toContainText("When is the next drop?");
  await comments.getByRole("link", { name: "Reply", exact: true }).click();
  await expect(page).toHaveURL(/\/inbox\/engagement\?item=/);
  const row = page.locator(`[data-engagement-id="${question}"]`);
  await expect(row.getByRole("textbox")).toBeFocused();

  // With nothing left to answer, Home says so.
  await row.getByRole("button", { name: "Ignore", exact: true }).click();
  await expect(row).toHaveCount(0);
  await page.goto(`/home?workspace=${workspace.id}`);
  await expect(page.getByTestId("home-comments")).toContainText("All answered.");

  // The posts list carries the same numbers on the published post.
  await page.goto(`/publications?tab=published&workspace=${workspace.id}`);
  await expect(page.getByTestId("post-performance")).toHaveText(
    "1.8K views · 42 likes · — comments",
  );
});

test("a newly connected account asks once about comments and results", async ({
  page,
  request,
}) => {
  const auth = await registerUser(request, `ask-features-${randomUUID()}@example.com`);
  const workspace = await createWorkspace(request, auth.token, "Asking studio");
  const studio = randomUUID();
  const second = randomUUID();
  execute(`INSERT INTO social_accounts (id,workspace_id,slug,platform,account_id,account_username,access_token_encrypted,is_active) VALUES
    ('${studio}','${workspace.id}','studio','bluesky','${studio}','studio.bsky.social','\\x00',true),
    ('${second}','${workspace.id}','second','bluesky','${second}','second.bsky.social','\\x00',true);`);
  await authenticatePage(page, auth.token, { interfaceMode: "simple" });
  await page.setViewportSize({ width: 1280, height: 900 });
  await page.goto(`/accounts?workspace=${workspace.id}`);

  const questions = page.getByTestId("account-feature-question");
  await expect(questions).toHaveCount(2);
  const first = questions.filter({ hasText: "studio.bsky.social" });
  await expect(first.getByRole("checkbox", { name: /Manage comments/ })).toBeChecked();
  await first.getByRole("checkbox", { name: /See results/ }).uncheck();
  await first.getByRole("button", { name: "Save", exact: true }).click();
  await expect(questions).toHaveCount(1);
  await questions.getByRole("button", { name: "Not now", exact: true }).click();
  await expect(questions).toHaveCount(0);

  // Comments is on for one account and results for none; the answers stay after a reload.
  await page.reload();
  const sidebar = page.locator('[data-sidebar="sidebar"]');
  await expect(sidebar.getByRole("link", { name: /^Inbox\b/ })).toBeVisible();
  await expect(questions).toHaveCount(0);
});
