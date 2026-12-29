import { randomUUID } from "node:crypto";
import { expect, test } from "@playwright/test";
import { execute } from "./database";
import { authenticatePage, createPublication, createWorkspace, registerUser } from "./helpers";

// A YouTube video that is out, but YouTube did not take its cover and playlist.
// This server has no YouTube app, so nothing here can reach the platform.
async function videoWithoutItsCover(
  request: Parameters<typeof registerUser>[0],
  extras: { extra: string; reason: string; adding_since?: string; waits_until?: string }[],
) {
  const { token } = await registerUser(request, `extras-${randomUUID()}@example.com`);
  const workspace = await createWorkspace(request, token, "Extras studio");
  const publication = await createPublication(request, token, workspace.id, "The last ferry");
  const account = randomUUID();
  const rendition = randomUUID();
  const missing = JSON.stringify(extras.map((item) => ({ ...item, post_id: "video-1" })));
  execute(`INSERT INTO social_accounts (id,workspace_id,slug,platform,account_id,account_username,access_token_encrypted,is_active)
    VALUES ('${account}','${workspace.id}','studio','youtube','${account}','Last Ferry','\\x00',true);
    UPDATE publications SET status='published',actual_run_at=now()-interval '1 hour' WHERE id='${publication.id}';
    INSERT INTO renditions (id,publication_id,social_account_id,target_key,platform,profile,status,body,external_id,external_url,missing_extras)
    VALUES ('${rendition}','${publication.id}','${account}','youtube','youtube','video','published','The last ferry','video-1','https://www.youtube.com/watch?v=video-1','${missing}');`);
  return { token, workspace, publication, rendition };
}

test("a published video names what it is missing, and adding it never publishes again", async ({
  page,
  request,
}) => {
  const { token, workspace, publication, rendition } = await videoWithoutItsCover(request, [
    { extra: "thumbnail", reason: "verify_phone" },
    { extra: "playlist", reason: "not_found" },
  ]);
  await authenticatePage(page, token, { interfaceMode: "simple" });
  await page.goto(`/publications?workspace=${workspace.id}&tab=published`);
  const row = page.getByTestId("publication-missing-extras");
  await expect(row).toContainText("Still missing: Cover image and Playlist");
  await row.getByRole("link", { name: "Add what is missing" }).click();

  const notice = page.getByTestId("missing-extras");
  // It is the first thing on the page, above the previews.
  await expect(notice).toBeInViewport();
  await expect(notice).toContainText("It is published, so do not post it again");
  await expect(notice).toContainText("verified phone number");
  execute(
    `UPDATE social_accounts SET is_active=false WHERE workspace_id='${workspace.id}' AND platform='youtube';`,
  );
  const add = notice.getByRole("button", { name: "Add what is missing" });
  await add.click();
  // The page follows the job and shows how it ended without a reload.
  await expect(notice).toContainText("PostCC can no longer use this account", { timeout: 30_000 });
  await expect(notice).not.toContainText("verified phone number");
  expect(
    execute(
      `SELECT string_agg(DISTINCT type, ',') FROM jobs WHERE scope_id IN ('${rendition}','${publication.id}');`,
    ),
  ).toContain("rendition_extras");
  expect(
    execute(
      `SELECT count(*) FROM jobs WHERE type='publish_publication' AND scope_id='${publication.id}';`,
    ),
  ).toMatch(/\b0\b/);

  // Everybody on the server shares YouTube's daily quota.
  const now = new Date().toISOString();
  execute(
    `UPDATE renditions SET missing_extras=jsonb_set(missing_extras,'{0,asked}','["${now}","${now}","${now}"]') WHERE id='${rendition}';`,
  );
  await add.click();
  await expect(page.getByText("already tried three times in the last hour")).toBeVisible();
});

test.describe("phone", () => {
  test.use({
    viewport: { width: 390, height: 844 },
    reducedMotion: "reduce",
    timezoneId: "Asia/Shanghai",
  });

  test("what waits for YouTube's next day says when it goes on and asks for nothing", async ({
    page,
    request,
  }) => {
    const { token, workspace, publication } = await videoWithoutItsCover(request, [
      {
        extra: "caption",
        reason: "busy",
        adding_since: new Date().toISOString(),
        waits_until: "2099-01-05T08:20:00Z",
      },
    ]);
    execute(
      `UPDATE publications SET actual_run_at='2026-12-01T10:05:00Z' WHERE id='${publication.id}';`,
    );
    await authenticatePage(page, token, { interfaceMode: "simple" });
    await page.goto(`/publications/${publication.id}?workspace_id=${workspace.id}`);
    const notice = page.getByTestId("missing-extras");
    await expect(notice).toContainText("PostCC has used most of what YouTube allows it in a day");
    // Both times are the workspace's, wherever the browser is.
    await expect(notice).toContainText(/adds this by itself after Jan 5, 2099, 8:20\sAM UTC/);
    await expect(page.getByText(/Dec 1, 2026, 10:05\sAM UTC$/).first()).toBeVisible();
    await expect(notice.getByRole("button")).toHaveCount(0);
    await expect(notice).toBeInViewport();
  });

  test("the notice and its buttons fit the screen", async ({ page, request }) => {
    const { token, workspace, publication } = await videoWithoutItsCover(request, [
      { extra: "thumbnail", reason: "verify_phone" },
      { extra: "caption", reason: "permission" },
    ]);
    await authenticatePage(page, token, { interfaceMode: "simple" });
    await page.goto(`/publications/${publication.id}?workspace_id=${workspace.id}`);
    const notice = page.getByTestId("missing-extras");
    for (const button of [
      notice.getByRole("link", { name: "Verify phone number" }),
      notice.getByRole("button", { name: "Reconnect account" }),
      notice.getByRole("button", { name: "Add what is missing" }),
    ])
      await expect(button).toBeInViewport();
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(
      390,
    );
  });
});
