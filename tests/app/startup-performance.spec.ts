import { randomUUID } from "node:crypto";
import { expect, test, type APIRequestContext, type Page } from "@playwright/test";
import { authenticatePage, createPublication, createWorkspace, registerUser } from "./helpers";

// Cold downloads and network failures must reach the network, not a service worker.
test.use({ serviceWorkers: "block" });

async function downloadedScriptBytes(page: Page): Promise<number> {
  return page.evaluate(() =>
    performance
      .getEntriesByType("resource")
      .filter(
        (entry): entry is PerformanceResourceTiming => entry instanceof PerformanceResourceTiming,
      )
      .filter((entry) => new URL(entry.name).pathname.endsWith(".js"))
      .reduce((total, entry) => total + entry.decodedBodySize, 0),
  );
}

/** Files the page asked the server for, with the document itself. */
async function downloadedFiles(page: Page): Promise<number> {
  return page.evaluate(
    () =>
      performance.getEntriesByType("navigation").length +
      performance.getEntriesByType("resource").length,
  );
}

/** Text that only the publish page's own script holds, whatever that file is called. */
const COMPOSER_SCRIPT = "simple-composer-sheet";

/** Settles when the publish page's script has arrived. */
function composerDownload(page: Page) {
  return page.waitForResponse(
    async (response) =>
      new URL(response.url()).pathname.endsWith(".js") &&
      (await response.text()).includes(COMPOSER_SCRIPT),
  );
}

async function signInToNewWorkspace(page: Page, request: APIRequestContext, name: string) {
  const { token } = await registerUser(request, `${name}-${randomUUID()}@example.com`);
  const workspace = await createWorkspace(request, token, name);
  await authenticatePage(page, token, { interfaceMode: "simple" });
  return { token, workspace };
}

test("a visitor's home page leaves the publish page on the server", async ({ page }) => {
  const scripts: Array<Promise<string>> = [];
  page.on("response", (response) => {
    if (new URL(response.url()).pathname.endsWith(".js")) scripts.push(response.text());
  });
  await page.goto("/");
  await expect(page.locator('a[href="/login"]').first()).toBeVisible();
  await page.waitForLoadState("networkidle");
  const bodies = await Promise.all(scripts);
  expect(bodies.length).toBeGreaterThan(0);
  expect(bodies.filter((body) => body.includes(COMPOSER_SCRIPT))).toHaveLength(0);
});

test("the publish page and a saved draft each open with at most 150 files", async ({
  page,
  request,
}) => {
  const { token, workspace } = await signInToNewWorkspace(page, request, "publish-page-files");
  const draft = await createPublication(request, token, workspace.id, "Saved for later");
  for (const address of ["/", `/publications/${draft.id}`]) {
    await page.goto(address);
    await expect(page.getByTestId("simple-composer-sheet")).toBeVisible();
    await page.waitForLoadState("networkidle");
    const files = await downloadedFiles(page);
    expect(files, address).toBeGreaterThan(20);
    expect(files, address).toBeLessThanOrEqual(150);
  }
});

test("New post opens from Home with files Home already fetched", async ({ page, request }) => {
  await signInToNewWorkspace(page, request, "publish-page-ready");
  const fetched = composerDownload(page);
  await page.goto("/home");
  await expect(page.getByTestId("home-workbench")).toBeVisible();
  await fetched;
  await page.waitForLoadState("networkidle");
  const late: string[] = [];
  await page.route("**/*.js", (route) => {
    late.push(route.request().url());
    return route.abort("failed");
  });
  await page.getByTestId("sidebar-new-post").click();
  await expect(page.getByTestId("simple-composer-sheet")).toBeVisible();
  expect(late).toEqual([]);
});

test("the publish page shows its frame while its files are on their way", async ({
  page,
  request,
}) => {
  await signInToNewWorkspace(page, request, "publish-page-frame");
  let release = () => {};
  const held = new Promise<void>((resolve) => (release = resolve));
  await page.route("**/_app/immutable/**/*.js", async (route) => {
    const response = await route.fetch();
    if ((await response.text()).includes(COMPOSER_SCRIPT)) await held;
    await route.fulfill({ response });
  });
  await page.goto("/");
  const frame = page.getByTestId("composer-frame");
  await expect(frame).toBeVisible();
  await expect(frame).toContainText("New post");
  await expect(page.getByTestId("sidebar-new-post")).toBeVisible();
  release();
  await expect(page.getByTestId("simple-composer-sheet")).toBeVisible();
  await expect(frame).toHaveCount(0);
});

test("a release that removed a dialog's files does not cost the post being written", async ({
  page,
  request,
}) => {
  await signInToNewWorkspace(page, request, "publish-page-release");
  await page.goto("/");
  const editor = page.getByTestId("simple-composer-sheet").locator('[contenteditable="true"]');
  await editor.first().fill("Half a thought");
  await page.waitForLoadState("networkidle");
  // The files of parts that were never opened are gone from the server.
  await page.route("**/*.js", (route) => route.fulfill({ status: 404, body: "" }));
  let reloads = 0;
  page.on("load", () => (reloads += 1));
  await page.getByTestId("simple-composer-open-library").click();
  await expect(page.getByText("This part of the page could not load.")).toBeVisible();
  // Nothing reloads under the writer's hands, also after the moment it takes elsewhere.
  await page.waitForTimeout(1_000);
  expect(reloads).toBe(0);
  await expect(editor.first()).toContainText("Half a thought");

  await page.unroute("**/*.js");
  await page.getByRole("button", { name: "Refresh", exact: true }).click();
  await expect(page).toHaveURL(/\/publications\/[^/]+$/);
  await expect(editor.first()).toContainText("Half a thought");
  await page.getByTestId("simple-composer-open-library").click();
  await expect(page.getByRole("dialog")).toBeVisible();
});

test("Appearance does not download every settings panel", async ({ page, request }) => {
  const { token } = await registerUser(request, `settings-budget-${randomUUID()}@example.com`);
  await createWorkspace(request, token, "Settings performance");
  await authenticatePage(page, token);
  await page.goto("/settings?tab=appearance");
  await expect(page.locator("[data-theme-library-card]").first()).toBeVisible();
  await page.waitForLoadState("networkidle");
  const scriptBytes = await downloadedScriptBytes(page);
  expect(scriptBytes).toBeGreaterThan(0);
  expect(scriptBytes).toBeLessThan(3_000_000);
});

test("login stays within its JavaScript budget with analytics disabled", async ({ page }) => {
  await page.goto("/login");
  await expect(page.getByRole("textbox", { name: "Email", exact: true })).toBeVisible();
  await page.waitForLoadState("networkidle");
  const scriptBytes = await downloadedScriptBytes(page);
  // Decoded bytes make the budget independent of server compression settings.
  // Production message modules carry every locale's text, so finishing a
  // translation pass grows this page even though only one locale renders.
  // The theme color validator loads only for custom themes; pulling it back
  // into startup adds about 190 KB and fails this budget.
  // Modules that load at startup import `zod/mini`; full `zod` is about 35 KB
  // larger and belongs in modules that load later.
  expect(scriptBytes).toBeGreaterThan(0);
  expect(scriptBytes).toBeLessThan(1_150_000);
});

test("a failed settings download leaves navigation usable and can recover", async ({
  page,
  request,
}) => {
  const { token } = await registerUser(request, `settings-recovery-${randomUUID()}@example.com`);
  await createWorkspace(request, token, "Settings recovery");
  await authenticatePage(page, token);
  await page.goto("/settings?tab=profile");
  await expect(page.locator('[data-slot="page-content"]').first()).toHaveAttribute(
    "aria-busy",
    "false",
  );
  await page.waitForLoadState("networkidle");
  await page.route("**/*.js", (route) => route.abort("failed"));
  await page.locator('[data-settings-tab="security"]').click();
  await expect(page.getByText("Could not load settings. Refresh to try again.")).toBeVisible();
  await expect(page.getByTestId("settings-navigation")).toBeVisible();
  await page.locator('[data-settings-tab="profile"]').click();
  await expect(page.locator('[data-slot="page-content"]').first()).toHaveAttribute(
    "aria-busy",
    "false",
  );
  await expect(page.getByText("Could not load settings. Refresh to try again.")).toHaveCount(0);
  await page.locator('[data-settings-tab="security"]').click();
  await expect(page.getByText("Could not load settings. Refresh to try again.")).toBeVisible();
  await page.unroute("**/*.js");
  await page.getByRole("button", { name: "Refresh", exact: true }).click();
  await expect(page).toHaveURL(/tab=security/);
  await expect(page.locator('[data-slot="page-content"]').first()).toHaveAttribute(
    "aria-busy",
    "false",
  );
  await expect(page.getByText("Could not load settings. Refresh to try again.")).toHaveCount(0);
});
