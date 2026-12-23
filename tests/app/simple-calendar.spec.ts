import { randomUUID } from "node:crypto";
import { expect, test } from "@playwright/test";
import sharp from "sharp";
import { execute } from "./database";
import { authenticatePage, createWorkspace, registerUser } from "./helpers";

// Tomorrow in UTC, the zone a new Workspace plans in.
function tomorrowKey() {
  return new Date(Date.now() + 24 * 60 * 60 * 1000).toISOString().slice(0, 10);
}

async function workspaceWithPlan(
  request: Parameters<typeof registerUser>[0],
  before?: (token: string, email: string) => Promise<void>,
) {
  const email = `calendar-plan-${randomUUID()}@example.com`;
  const auth = await registerUser(request, email);
  // A team made first; the one made last is the one the app opens.
  await before?.(auth.token, email);
  const workspace = await createWorkspace(request, auth.token, "Calendar plans");
  const updated = await request.patch("/api/v1/posting-plans/default", {
    headers: { Authorization: `Bearer ${auth.token}` },
    data: {
      workspace_id: workspace.id,
      times: [{ days: [0, 1, 2, 3, 4, 5, 6], hour: 10, minute: 0 }],
    },
  });
  expect(updated.ok()).toBe(true);
  return { token: auth.token, workspace, email };
}

test("the calendar draws the plan's open times and starts posts from them or from an empty day", async ({
  page,
  request,
}) => {
  const { token, workspace, email } = await workspaceWithPlan(request);
  const tomorrow = tomorrowKey();
  // An afternoon post on the same day, after the plan's morning time.
  const account = randomUUID();
  const post = randomUUID();
  execute(`INSERT INTO social_accounts (id,workspace_id,slug,platform,account_id,account_username,access_token_encrypted,is_active)
      VALUES ('${account}','${workspace.id}','plans','bluesky','${account}','plans.bsky.social','\\x00',true);
    INSERT INTO publications (id,workspace_id,created_by,source_content,title,source_text,status,scheduled_at,created_at,updated_at)
      VALUES ('${post}','${workspace.id}',(SELECT id FROM users WHERE email = '${email}'),'','Afternoon post','Afternoon post','scheduled','${tomorrow}T15:00:00Z',now(),now());
    INSERT INTO renditions (id,publication_id,social_account_id,target_key,platform,profile,status,body,position)
      VALUES ('${randomUUID()}','${post}','${account}','post','bluesky','short_text','scheduled','Afternoon post',0);`);
  await authenticatePage(page, token, { interfaceMode: "simple" });
  await page.setViewportSize({ width: 1280, height: 900 });
  await page.emulateMedia({ reducedMotion: "reduce" });
  await page.goto(`/calendar?workspace=${workspace.id}`);

  const day = page.locator(`[data-calendar-day="${tomorrow}"]`);
  const slot = day.locator('[data-calendar-plan-slot="10:00"]');
  await expect(slot).toBeVisible();
  // The day reads by the clock: the morning's open time comes before the afternoon's post.
  await expect(day.locator("[data-calendar-plan-slot], [data-calendar-item]")).toHaveText([
    /10:00 AM/,
    /3:00 PM/,
  ]);
  // An open time reads like the times of the posts beside it.
  await expect(slot).toHaveText("10:00 AM");
  await slot.click();
  await expect(page).toHaveURL(new RegExp(`date=${tomorrow}&time=10%3A00`));

  await page.goto(`/calendar?workspace=${workspace.id}`);
  await page.locator(`[data-calendar-empty-day="${tomorrow}"]`).click();
  await expect(page).toHaveURL(new RegExp(`date=${tomorrow}`));
  expect(new URL(page.url()).searchParams.get("time")).toBeNull();
});

test("the calendar shows the open team, not the person's other teams", async ({
  page,
  request,
}) => {
  const { token, workspace } = await workspaceWithPlan(request, async (token, email) => {
    const other = await createWorkspace(request, token, "Other team");
    const account = randomUUID();
    const post = randomUUID();
    const at = `${tomorrowKey()}T12:00:00Z`;
    execute(`INSERT INTO social_accounts (id,workspace_id,slug,platform,account_id,account_username,access_token_encrypted,is_active)
        VALUES ('${account}','${other.id}','other','bluesky','${account}','other.bsky.social','\\x00',true);
      INSERT INTO publications (id,workspace_id,created_by,source_content,title,source_text,status,scheduled_at,created_at,updated_at)
        VALUES ('${post}','${other.id}',(SELECT id FROM users WHERE email = '${email}'),'','Other team post','Other team post','scheduled','${at}',now(),now());
      INSERT INTO renditions (id,publication_id,social_account_id,target_key,platform,profile,status,body,position)
        VALUES ('${randomUUID()}','${post}','${account}','post','bluesky','short_text','scheduled','Other team post',0);`);
  });
  await authenticatePage(page, token, { interfaceMode: "simple" });
  await page.setViewportSize({ width: 1280, height: 900 });
  await page.goto(`/calendar?workspace=${workspace.id}`);

  // With one team on the page, its plan's open times are drawn.
  const day = page.locator(`[data-calendar-day="${tomorrowKey()}"]`);
  await expect(day.locator('[data-calendar-plan-slot="10:00"]')).toBeVisible();
  await expect(page.getByText("Other team post")).toHaveCount(0);
  // Showing the open team is where the calendar starts, not a filter the person set.
  await expect(page.getByRole("button", { name: "Filters", exact: true })).toBeVisible();
});

test("a post's cover leads its calendar entry, and a post without media has none", async ({
  page,
  request,
}) => {
  const email = `calendar-cover-${randomUUID()}@example.com`;
  const auth = await registerUser(request, email);
  const workspace = await createWorkspace(request, auth.token, "Calendar covers");
  const buffer = await sharp({
    create: { width: 90, height: 160, channels: 3, background: { r: 230, g: 80, b: 60 } },
  })
    .png()
    .toBuffer();
  const upload = await request.post("/api/v1/media/upload", {
    headers: { Authorization: `Bearer ${auth.token}` },
    multipart: {
      workspace_id: workspace.id,
      file: { name: "cover.png", mimeType: "image/png", buffer },
    },
  });
  expect(upload.ok(), await upload.text()).toBe(true);
  const media = ((await upload.json()) as { id: string }).id;
  const account = randomUUID();
  const author = `(SELECT id FROM users WHERE email = '${email}')`;
  const posts = [
    { id: randomUUID(), rendition: randomUUID(), title: "With a cover", hour: 12 },
    { id: randomUUID(), rendition: randomUUID(), title: "Text only", hour: 15 },
  ];
  execute(
    [
      `INSERT INTO social_accounts (id,workspace_id,slug,platform,account_id,account_username,access_token_encrypted,is_active)
        VALUES ('${account}','${workspace.id}','covers','tiktok','${account}','covers','\\x00',true);`,
      ...posts.map(
        (
          post,
        ) => `INSERT INTO publications (id,workspace_id,created_by,source_content,title,source_text,status,scheduled_at,created_at,updated_at)
        VALUES ('${post.id}','${workspace.id}',${author},'','${post.title}','${post.title}','scheduled','${tomorrowKey()}T${post.hour}:00:00Z',now(),now());
      INSERT INTO renditions (id,publication_id,social_account_id,target_key,platform,profile,status,body,position)
        VALUES ('${post.rendition}','${post.id}','${account}','post','tiktok','short_video','scheduled','${post.title}',0);`,
      ),
      `INSERT INTO rendition_media (rendition_id,media_id,role,display_order) VALUES ('${posts[0].rendition}','${media}','attachment',0);`,
    ].join("\n"),
  );

  await authenticatePage(page, auth.token, { interfaceMode: "simple" });
  await page.setViewportSize({ width: 1280, height: 900 });
  await page.goto("/calendar");
  const day = page.locator(`[data-calendar-day="${tomorrowKey()}"]`);
  const covered = day.locator("[data-calendar-item]", { hasText: "With a cover" });
  const plain = day.locator("[data-calendar-item]", { hasText: "Text only" });
  await expect(plain).toBeVisible();
  // The picture is the post's own media, loaded and drawn before the time.
  const cover = covered.locator("img");
  await expect(cover).toBeVisible();
  await expect
    .poll(() => cover.evaluate((image: HTMLImageElement) => image.naturalWidth))
    .toBeGreaterThan(0);
  expect(
    await covered.evaluate((chip) => {
      const image = chip.querySelector("img")!.getBoundingClientRect();
      const time = chip.querySelector("time")!.getBoundingClientRect();
      return image.right <= time.left;
    }),
  ).toBe(true);
  await expect(plain.locator("img")).toHaveCount(0);
});

test("the sidebar lists the connected accounts, and choosing one shows only its posts", async ({
  page,
  request,
}) => {
  const email = `calendar-account-${randomUUID()}@example.com`;
  const auth = await registerUser(request, email);
  const workspace = await createWorkspace(request, auth.token, "Calendar accounts");
  const author = `(SELECT id FROM users WHERE email = '${email}')`;
  const accounts = [
    { id: randomUUID(), name: "harbor", platform: "tiktok", title: "Harbor post" },
    { id: randomUUID(), name: "summit", platform: "mastodon", title: "Summit post" },
  ];
  execute(
    accounts
      .map((account) => {
        const post = randomUUID();
        return `INSERT INTO social_accounts (id,workspace_id,slug,platform,account_id,account_username,access_token_encrypted,is_active)
        VALUES ('${account.id}','${workspace.id}','${account.name}','${account.platform}','${account.id}','${account.name}','\\x00',true);
      INSERT INTO publications (id,workspace_id,created_by,source_content,title,source_text,status,scheduled_at,created_at,updated_at)
        VALUES ('${post}','${workspace.id}',${author},'','${account.title}','${account.title}','scheduled','${tomorrowKey()}T12:00:00Z',now(),now());
      INSERT INTO renditions (id,publication_id,social_account_id,target_key,platform,profile,status,body,position)
        VALUES ('${randomUUID()}','${post}','${account.id}','post','${account.platform}','short_text','scheduled','${account.title}',0);`;
      })
      .join("\n"),
  );

  await authenticatePage(page, auth.token, { interfaceMode: "simple" });
  await page.setViewportSize({ width: 1280, height: 900 });
  await page.goto("/calendar");
  const day = page.locator(`[data-calendar-day="${tomorrowKey()}"]`);
  const harborPost = day.locator("[data-calendar-item]", { hasText: "Harbor post" });
  const summitPost = day.locator("[data-calendar-item]", { hasText: "Summit post" });
  await expect(harborPost).toBeVisible();
  await expect(summitPost).toBeVisible();

  const list = page.getByTestId("sidebar-accounts");
  await expect(list.getByRole("link")).toHaveCount(2);
  const harbor = list.getByRole("link", { name: /harbor/ });
  await harbor.click();
  await expect(harbor).toHaveAttribute("aria-current", "true");
  await expect(harborPost).toBeVisible();
  await expect(summitPost).toHaveCount(0);
  // The filter names the account and survives a reload, because it lives in the address.
  await page.reload();
  await expect(page.getByRole("button", { name: /^Remove: .*harbor/ })).toBeVisible();
  await expect(harborPost).toBeVisible();
  await expect(summitPost).toHaveCount(0);

  // Choosing the open account again shows every account.
  await harbor.click();
  await expect(harbor).not.toHaveAttribute("aria-current", "true");
  await expect(summitPost).toBeVisible();

  // The list reads the same account: the view switch carries it over, and from the list
  // the sidebar filters the list instead of leaving for the calendar.
  await harbor.click();
  await page
    .getByRole("navigation", { name: "Post view" })
    .getByRole("link", { name: "List", exact: true })
    .click();
  await expect(page).toHaveURL(/\/publications\?.*account=/);
  await page.getByRole("tab", { name: "Scheduled", exact: true }).click();
  const posts = page.getByTestId("publication-list");
  await expect(posts).toContainText("Harbor post");
  await expect(posts).not.toContainText("Summit post");
  await expect(harbor).toHaveAttribute("aria-current", "true");
  await list.getByRole("link", { name: /summit/ }).click();
  await expect(page).toHaveURL(/\/publications\?.*account=/);
  await expect(posts).toContainText("Summit post");
  await expect(posts).not.toContainText("Harbor post");
  const filter = page.getByRole("button", { name: "View by account", exact: true });
  await expect(filter).toContainText("summit");
  await filter.click();
  await page.getByRole("option", { name: "All accounts", exact: true }).click();
  await expect(page).not.toHaveURL(/account=/);
  await expect(posts).toContainText("Harbor post");
  await expect(posts).toContainText("Summit post");
});

test.describe("phone", () => {
  test.use({ viewport: { width: 390, height: 844 }, reducedMotion: "reduce" });

  test("the day's agenda lists the plan's open times", async ({ page, request }) => {
    const { token, workspace } = await workspaceWithPlan(request);
    await authenticatePage(page, token, { interfaceMode: "simple" });
    const tomorrow = tomorrowKey();
    await page.goto(`/calendar?workspace=${workspace.id}`);
    await page.locator(`[data-calendar-date="${tomorrow}"]`).click();
    const open = page.getByRole("list", { name: "Open posting times" }).getByRole("button");
    await expect(open).toHaveCount(1);
    await expect(open).toContainText("10:00");
    await open.click();
    await expect(page).toHaveURL(new RegExp(`date=${tomorrow}&time=10%3A00`));
  });
});
