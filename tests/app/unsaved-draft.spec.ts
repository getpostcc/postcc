import { randomUUID } from "node:crypto";
import { expect, test, type APIRequestContext, type Page } from "@playwright/test";
import { execute } from "./database";
import { authenticatePage, createWorkspace, registerUser } from "./helpers";

const postText = (page: Page) => page.getByRole("textbox", { name: "Post text", exact: true });

/** The simple publish page of a team with one account, ready to be typed in. */
async function openNewPost(page: Page, request: APIRequestContext) {
  const auth = await registerUser(request, `unsaved-${randomUUID()}@example.com`);
  const workspace = await createWorkspace(request, auth.token, "Unsaved text");
  const account = randomUUID();
  execute(
    `INSERT INTO social_accounts (id,workspace_id,slug,platform,account_id,account_username,access_token_encrypted,is_active) VALUES ('${account}','${workspace.id}','unsaved-${account}','bluesky','${account}','studio','\\x00',true);`,
  );
  await authenticatePage(page, auth.token, { interfaceMode: "simple" });
  await page.goto("/");
  await expect(postText(page)).toBeVisible();
  const stored = async () => {
    const response = await request.get(`/api/v1/publications?workspace_id=${workspace.id}`, {
      headers: { Authorization: `Bearer ${auth.token}` },
    });
    return ((await response.json()) as { source_text: string }[]).map((post) => post.source_text);
  };
  return { workspace, account, stored };
}

/** Holds the save that creates the post until it is let go. */
async function holdCreation(page: Page) {
  let letGo = () => {};
  const released = new Promise<void>((resolve) => (letGo = resolve));
  let reached = () => {};
  const started = new Promise<void>((resolve) => (reached = resolve));
  await page.route("**/api/v1/publications", async (route) => {
    if (route.request().method() !== "POST") return route.fallback();
    reached();
    await released;
    await route.continue();
  });
  return { started, letGo: () => letGo() };
}

async function startNewPost(page: Page) {
  // Within the app, as people do: what the page remembers is part of the test.
  await page.getByRole("link", { name: "New post", exact: true }).click();
  await expect(postText(page)).toBeVisible();
}

test.describe("text of a post that is saved", () => {
  // Route the held request through Playwright on every navigation.
  test.use({ serviceWorkers: "block" });

  test("words typed while it is first saved stay with it, and the next post starts empty", async ({
    page,
    request,
  }) => {
    const { stored } = await openNewPost(page, request);
    const creation = await holdCreation(page);
    await postText(page).fill("First words");
    await creation.started;
    await postText(page).press("End");
    await postText(page).pressSequentially(" and more");
    await page.getByRole("radio", { name: /Schedule for later/ }).click();
    await page.keyboard.press("Escape");
    creation.letGo();
    await expect.poll(stored).toEqual(["First words and more"]);

    await page.goto("/");
    await expect(postText(page)).toBeVisible();
    await expect(page.getByTestId("simple-composer-status")).toBeVisible();
    await expect(postText(page)).toHaveText("");
    await expect(page.getByText("Restored unsaved text")).toHaveCount(0);
  });

  test("leaving while it is first saved keeps nothing back for the next post", async ({
    page,
    request,
  }) => {
    const { stored } = await openNewPost(page, request);
    const creation = await holdCreation(page);
    await postText(page).fill("Left in the middle");
    await creation.started;
    // The page waits for the save, then goes where it was asked to.
    await page.getByRole("link", { name: "Accounts", exact: true }).first().click();
    creation.letGo();
    await expect(page).toHaveURL(/\/accounts/);
    expect(await stored()).toEqual(["Left in the middle"]);
    await startNewPost(page);
    await page.waitForTimeout(800);
    await expect(postText(page)).toHaveText("");
  });

  test("a save whose answer got lost is recognised on the server", async ({ page, request }) => {
    const { stored } = await openNewPost(page, request);
    let lost = false;
    await page.route("**/api/v1/publications", async (route) => {
      if (route.request().method() !== "POST") return route.fallback();
      await route.fetch();
      lost = true;
      await route.abort("connectionreset");
    });
    await postText(page).fill("Stored, but nobody heard");
    await expect.poll(() => lost).toBe(true);
    expect(await stored()).toEqual(["Stored, but nobody heard"]);

    await page.goto("/");
    await expect(postText(page)).toBeVisible();
    await page.waitForTimeout(800);
    await expect(postText(page)).toHaveText("");
  });

  test("text that never reached the server is there again after a reload", async ({
    page,
    request,
  }) => {
    const { stored } = await openNewPost(page, request);
    let refused = false;
    await page.route("**/api/v1/publications", async (route) => {
      if (route.request().method() !== "POST" || refused) return route.fallback();
      refused = true;
      await route.abort("internetdisconnected");
    });
    await postText(page).fill("Written without a network");
    await expect.poll(() => refused).toBe(true);
    await page.goto("/");
    await expect(postText(page)).toHaveText("Written without a network");
    await expect.poll(stored).toEqual(["Written without a network"]);
  });
});
