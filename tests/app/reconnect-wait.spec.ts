import { randomUUID } from "node:crypto";
import { expect, test } from "@playwright/test";
import { execute } from "./database";
import { authenticatePage, createPublication, createWorkspace, registerUser } from "./helpers";

// A post that was due yesterday and waits for its Bluesky account. This server
// has no way to reach Bluesky, so nothing here can be published.
async function postThatWaits(
  request: Parameters<typeof registerUser>[0],
  { title = "The last ferry", account = "ferry.bsky.social", late = false } = {},
) {
  const { token } = await registerUser(request, `waits-${randomUUID()}@example.com`);
  const workspace = await createWorkspace(request, token, "Harbour studio");
  const publication = await createPublication(request, token, workspace.id, title);
  const accountID = randomUUID();
  const rendition = randomUUID();
  const job = randomUUID();
  const batch = randomUUID();
  execute(`INSERT INTO social_accounts (id,workspace_id,slug,platform,account_id,account_username,access_token_encrypted,is_active,preflight_failure)
    VALUES ('${accountID}','${workspace.id}','ferry','bluesky','${accountID}','${account}','\\x00',true,'reconnect_required');
    UPDATE publications SET status='scheduled',scheduled_at=date_trunc('minute',now()-interval '1 day'),actual_run_at=date_trunc('minute',now()-interval '1 day') WHERE id='${publication.id}';
    INSERT INTO renditions (id,publication_id,social_account_id,target_key,platform,profile,output_profile,status,body,reconnect_wait_at)
    VALUES ('${rendition}','${publication.id}','${accountID}','bluesky','bluesky','short_text','bluesky.post','scheduled','${title}',now()-interval '1 day');
    INSERT INTO jobs (id,type,scope_id,payload,status,run_at,created_at)
    VALUES ('${job}','publish_publication','${publication.id}',jsonb_build_object('publication_id','${publication.id}','rendition_id','${rendition}','authorization_batch_id','${batch}','waiting_since',now()-interval '1 day'),'pending',now()+interval '6 days',now());
    INSERT INTO publication_authorizations (id,batch_id,job_id,workspace_id,publication_id,rendition_id,action,actor_origin,actor_user_id,publication_revision,social_account_id,target_key,scheduled_at,content_hash,media_hash,settings_hash,policy_mode,confirmed_at)
    SELECT '${randomUUID()}','${batch}','${job}','${workspace.id}','${publication.id}','${rendition}','publish','worker',created_by,1,'${accountID}','bluesky',scheduled_at,'sha256:a','sha256:a','sha256:a','scheduled',now() FROM publications WHERE id='${publication.id}';`);
  // The account came back more than a day after the planned time.
  if (late)
    execute(`UPDATE social_accounts SET preflight_failure='' WHERE id='${accountID}';
      UPDATE renditions SET reconnect_wait_at=NULL,reconnect_ask_at=now() WHERE id='${rendition}';
      UPDATE jobs SET run_at=now()+interval '7 days' WHERE id='${job}';`);
  return { token, workspace, publication, accountID };
}

const waitingJobs = (publicationID: string) =>
  execute(
    `SELECT 'jobs=' || count(*) || ' days=' || coalesce(round(extract(epoch from max(run_at)-now())/86400),0) FROM jobs WHERE type='publish_publication' AND status='pending' AND scope_id='${publicationID}';`,
  );

test("a post that waits for its account says so everywhere and can still be changed", async ({
  page,
  request,
}) => {
  const { token, workspace, publication, accountID } = await postThatWaits(request);
  await authenticatePage(page, token, { interfaceMode: "simple" });
  await page.goto("/home");
  const attention = page.getByTestId("home-reconnect");
  await expect(attention).toContainText("ferry.bsky.social");
  await expect(attention.getByTestId("home-reconnect-wait")).toContainText("It is kept until");

  await page.goto(`/publications?workspace=${workspace.id}&tab=scheduled`);
  const row = page.getByTestId("publication-reconnect-wait");
  await expect(row).toContainText("Waits for");
  await expect(row).toContainText("ferry.bsky.social");
  await expect(row.getByRole("link", { name: "Reconnect account" })).toHaveAttribute(
    "href",
    new RegExp(accountID),
  );

  await page.goto(`/publications/${publication.id}?workspace_id=${workspace.id}`);
  const notice = page.getByTestId("reconnect-wait");
  await expect(notice).toBeInViewport();
  await expect(notice).toContainText("so you are asked before it goes out");

  // New words do not need a new time, and the seven days go on.
  await page.getByRole("textbox").first().fill("The last ferry, retold");
  const save = page.getByRole("button", { name: "Save changes" });
  await expect(save).toBeEnabled();
  await save.click();
  await expect(page.getByText("Edits saved")).toBeVisible();
  expect(waitingJobs(publication.id)).toContain("jobs=1 days=6");
  expect(
    execute(
      `SELECT body FROM renditions WHERE publication_id='${publication.id}' AND reconnect_wait_at IS NOT NULL;`,
    ),
  ).toContain("retold");

  await page
    .getByTestId("reconnect-wait")
    .getByRole("button", { name: "Reconnect account" })
    .click();
  await expect(page).toHaveURL(new RegExp(`account_id=${accountID}`));
});

test("a post that is a day late goes out only when its author says so", async ({
  page,
  request,
}) => {
  const { token, workspace, publication } = await postThatWaits(request, { late: true });
  await authenticatePage(page, token, { interfaceMode: "simple" });
  await page.goto("/home");
  const question = page.getByTestId("home-late");
  await expect(question).toContainText("Still send these posts?");
  await expect(question).toContainText("The last ferry");

  await page.goto(`/publications?workspace=${workspace.id}&tab=scheduled`);
  const row = page.getByTestId("publication-late-post");
  await expect(row).toContainText("Still send it to @ferry.bsky.social?");
  await row.getByRole("link", { name: "Decide" }).click();

  const notice = page.getByTestId("late-post");
  await expect(notice).toBeInViewport();
  await expect(notice).toContainText("Still send this post?");
  await expect(notice).toContainText("new time below");
  expect(waitingJobs(publication.id)).toContain("jobs=1 days=7");
  await notice.getByRole("button", { name: "Send now" }).click();
  await expect(page.getByText("The post is on its way.", { exact: false }).first()).toBeVisible();
  await expect(notice).toHaveCount(0);
  // This server cannot reach Bluesky, so the one try ends in a failure that says so.
  await expect
    .poll(() =>
      execute(
        `SELECT 'tries=' || count(*) FROM jobs j JOIN publication_authorizations a ON a.job_id=j.id WHERE j.scope_id='${publication.id}' AND a.policy_mode='retry';`,
      ),
    )
    .toContain("tries=1");
  expect(
    execute(
      `SELECT 'asked=' || count(*) FROM renditions WHERE publication_id='${publication.id}' AND reconnect_ask_at IS NOT NULL;`,
    ),
  ).toContain("asked=0");
});

test("a late post that is not wanted any more goes back to the drafts", async ({
  page,
  request,
}) => {
  const { token, workspace, publication } = await postThatWaits(request, { late: true });
  await authenticatePage(page, token, { interfaceMode: "simple" });
  await page.goto(`/publications/${publication.id}?workspace_id=${workspace.id}`);
  await page.getByTestId("late-post").getByRole("button", { name: "Don't send" }).click();
  await expect(
    page.getByText("It is back in your drafts.", { exact: false }).first(),
  ).toBeVisible();
  await expect(page.getByTestId("late-post")).toHaveCount(0);
  await expect(page.getByRole("textbox").first()).toBeVisible();
  expect(waitingJobs(publication.id)).toContain("jobs=0");
  expect(
    execute(`SELECT 'is ' || status FROM publications WHERE id='${publication.id}';`),
  ).toContain("is draft");
});

test.describe("phone", () => {
  test.use({ viewport: { width: 390, height: 844 }, reducedMotion: "reduce" });

  test("the notice, its button and the post fit the screen", async ({ page, request }) => {
    const { token, workspace, publication } = await postThatWaits(request);
    await authenticatePage(page, token, { interfaceMode: "simple" });
    await page.goto(`/publications/${publication.id}?workspace_id=${workspace.id}`);
    const notice = page.getByTestId("reconnect-wait");
    await expect(notice.getByRole("button", { name: "Reconnect account" })).toBeInViewport();
    await expect(page.getByText("Post to", { exact: true })).toBeInViewport();
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(
      390,
    );
  });

  test("both answers about a late post are within reach", async ({ page, request }) => {
    const { token, workspace, publication } = await postThatWaits(request, { late: true });
    await authenticatePage(page, token, { interfaceMode: "simple" });
    await page.goto(`/publications/${publication.id}?workspace_id=${workspace.id}`);
    const notice = page.getByTestId("late-post");
    await expect(notice.getByRole("button", { name: "Send now" })).toBeInViewport();
    await expect(notice.getByRole("button", { name: "Don't send" })).toBeInViewport();
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(
      390,
    );
  });
});
