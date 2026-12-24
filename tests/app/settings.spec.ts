import { randomUUID } from "node:crypto";
import { execute } from "./database";
import {
  expect,
  test,
  type APIRequestContext,
  type Page,
  expect as baseExpect,
} from "@playwright/test";
import {
  authenticatePage,
  composerDestinations,
  createPublication,
  createWorkspace,
  markHostedEdition,
  openComposerPlatformSettings,
  registerUser,
  assignBuiltInTheme,
} from "./helpers";
import { readFile } from "node:fs/promises";

test.describe("integration settings", () => {
  test("a first Slack connection opens the composer with that channel selected", async ({
    page,
    request,
  }) => {
    const email = `channel-${randomUUID()}@example.com`;
    const { token } = await registerUser(request, email);
    execute(`UPDATE users SET is_admin = TRUE WHERE email = '${email}'`);
    const workspace = await createWorkspace(request, token, "Local accounts");
    await authenticatePage(page, token);
    const channel = randomUUID();
    await page.route("/api/v1/accounts/slack/channel", async (route) => {
      execute(`INSERT INTO social_accounts
        (id,workspace_id,slug,platform,account_id,account_username,access_token_encrypted,is_active)
        VALUES ('${channel}','${workspace.id}','updates','slack','C0123456789','#updates','',true)`);
      await route.fulfill({
        json: {
          workspace_id: workspace.id,
          account_id: channel,
          account_ids: [channel],
          open_fresh_composer: true,
        },
      });
    });
    await page.goto("/accounts");
    const slack = page
      .getByRole("listitem")
      .filter({ has: page.getByRole("heading", { name: "Slack", exact: true }) });
    // Every row's button says Connect, so each is described by its platform.
    const connect = slack.getByRole("button", { name: "Connect", exact: true });
    await expect(connect).toHaveAccessibleDescription("Slack");
    await connect.click();
    const dialog = page.getByRole("dialog", { name: "Connect a Slack channel" });
    await dialog.getByLabel("Channel ID").fill("C0123456789");
    await dialog.getByLabel("Slack bot token").fill("offline-placeholder");
    await dialog.getByRole("button", { name: "Connect", exact: true }).click();
    await expect(
      composerDestinations(page).getByRole("tab", { name: /updates, Slack/ }),
    ).toBeVisible();
  });

  async function openDiscordPublication(page: Page, request: APIRequestContext) {
    const { token } = await registerUser(request, `bot-settings-${randomUUID()}@example.com`);
    const workspace = await createWorkspace(request, token, "Integration settings");
    const accountID = randomUUID();
    execute(`INSERT INTO social_accounts
      (id, workspace_id, slug, platform, account_id, account_username, access_token_encrypted,
       capability_state_json, is_active)
      VALUES ('${accountID}', '${workspace.id}', 'discord-test', 'discord', 'guild-test',
      'Test server', '\\x00', '{"connection_type":"bot"}', true);`);
    const publication = await createPublication(
      request,
      token,
      workspace.id,
      "A clearly labelled local test draft.",
      {
        title: "Integration settings check",
        social_account_ids: [accountID],
      },
    );
    await page.route(`**/api/v1/accounts/${accountID}/publishing-options/**`, (route) =>
      route.fulfill({
        json: {
          options: [
            { value: "channel-test", label: "#test-posts" },
            { value: "channel-updates", label: "#updates" },
          ],
        },
      }),
    );
    await authenticatePage(page, token);
    await page.addInitScript(() => localStorage.setItem("mode-watcher-mode", "light"));
    await page.emulateMedia({ colorScheme: "light", reducedMotion: "reduce" });
    await page.setViewportSize({ width: 1440, height: 900 });
    await page.goto(`/publications/${publication.id}`);
  }

  test(`Discord Social Set defaults persist at 1440px in light`, async ({ page, request }) => {
    const errors: string[] = [];
    page.on("pageerror", (error) => errors.push(error.message));
    await openDiscordPublication(page, request);
    const dialog = page.getByRole("dialog", { name: "Discord settings", exact: true });
    await page.getByTestId("composer-account-control").click();
    await page.getByRole("button", { name: "Manage Social Sets", exact: true }).click();
    const manager = page.getByRole("dialog", { name: "Manage Social Sets", exact: true });
    await manager.getByRole("textbox", { name: "Set name", exact: true }).fill("Launch updates");
    await manager.getByLabel("Default format: Test server", { exact: true }).click();
    await page.getByRole("option", { name: "Discord message", exact: true }).click();
    await manager.getByRole("button", { name: "Edit post settings", exact: true }).click();
    await expect(dialog).toBeVisible();
    const channel = dialog.getByRole("combobox", { name: "Channel", exact: true });
    await channel.click();
    await page.getByRole("option", { name: "#test-posts", exact: true }).click();
    await dialog.getByRole("button", { name: "Done", exact: true }).click();
    const save = manager.getByRole("button", { name: "Save", exact: true });
    async function saveAndClose(method: "POST" | "PUT", path: string) {
      const saved = page.waitForResponse(
        (response) => response.url().endsWith(path) && response.request().method() === method,
      );
      await save.click();
      const response = await saved;
      expect(response.ok(), await response.text()).toBe(true);
      await expect(save).toBeEnabled();
      await page.keyboard.press("Escape");
      await expect(manager).not.toBeVisible();
      return response.json();
    }

    const socialSet = await saveAndClose("POST", "/api/v1/social-sets");
    expect(socialSet.accounts[0].default_settings).toEqual({ channel_id: "channel-test" });
    await page.getByTestId("composer-account-control").click();
    await page.getByRole("button", { name: "Manage Social Sets", exact: true }).click();
    await manager.getByRole("button", { name: "Edit post settings", exact: true }).click();
    await expect(channel).toContainText("#test-posts");
    await channel.click();
    await page.getByRole("option", { name: "#updates", exact: true }).click();
    await dialog.getByRole("button", { name: "Done", exact: true }).click();
    const updated = await saveAndClose("PUT", `/api/v1/social-sets/${socialSet.id}`);
    expect(updated.accounts[0].default_settings).toEqual({ channel_id: "channel-updates" });
    await page.goto("/");
    await expect(page.getByTestId("composer-account-control")).toContainText("Launch updates");
    await composerDestinations(page)
      .getByRole("tab", { name: /^Test server/ })
      .click();
    await openComposerPlatformSettings(page);
    await expect(channel).toContainText("#updates");
    await dialog.getByRole("button", { name: "Done", exact: true }).click();
    expect(errors).toEqual([]);
  });
});

test.describe("workspace settings", () => {
  test("the settings list starts short, keeps a linked destination and opens up on request", async ({
    page,
    request,
  }) => {
    const { token } = await registerUser(request, `settings-simple-${randomUUID()}@example.com`);
    await createWorkspace(request, token, "Simple settings");
    await authenticatePage(page, token, { interfaceMode: "simple" });
    await page.setViewportSize({ width: 1440, height: 900 });
    await page.goto("/settings?tab=profile");
    const rail = page.getByRole("navigation", { name: "Settings sections", exact: true });
    await expect(rail.getByRole("link", { name: "Preferences", exact: true })).toBeVisible();
    await expect(rail.getByRole("link", { name: "Members", exact: true })).toBeVisible();
    for (const name of ["Developer access", "Appearance", "Single sign-on"]) {
      await expect(rail.getByRole("link", { name, exact: true })).toHaveCount(0);
    }
    // The short list is grouped the way a solo publisher looks for things.
    const headings = rail.locator("p.text-xs");
    // (The first person on a fresh test server also administers it, which adds Instance last.)
    await expect(headings).toContainText(["My account", "Preferences", "Team", "Publishing"]);

    // Connecting an AI assistant starts from Settings: the address, and the steps.
    await rail.getByRole("link", { name: "AI assistant", exact: true }).click();
    await expect(page.getByLabel("Address to enter", { exact: true })).toHaveValue(
      new URL("/mcp", page.url()).href,
    );
    await expect(page.getByRole("link", { name: "Steps for each assistant" })).toHaveAttribute(
      "href",
      "https://getpostcc.com/help/ai-assistant/",
    );
    await expect(
      page
        .getByRole("complementary")
        .or(page.locator("[data-testid=sidebar-help]"))
        .getByRole("link", { name: "Help" }),
    ).toHaveAttribute("href", "https://getpostcc.com/help/");

    // Notifications leave out the features simple mode does not show.
    await rail.getByRole("link", { name: "Notifications", exact: true }).click();
    await expect(page.getByText("Publish failed", { exact: true }).first()).toBeVisible();
    await expect(page.getByText("New message", { exact: true })).toHaveCount(0);

    // A link to a destination outside the short list still shows where it landed.
    await page.goto("/settings?tab=developer");
    await expect(rail.getByRole("link", { name: "Developer access", exact: true })).toHaveAttribute(
      "aria-current",
      "page",
    );
    await expect(rail.getByRole("link", { name: "Appearance", exact: true })).toHaveCount(0);

    await rail.getByRole("button", { name: "All features", exact: true }).click();
    await expect(rail.getByRole("link", { name: "Appearance", exact: true })).toBeVisible();
  });

  test("Preferences on the hosted service says nothing about statistics it does not collect", async ({
    page,
    request,
  }) => {
    const auth = await registerUser(request, `usage-data-${Date.now()}@example.com`);
    await createWorkspace(request, auth.token, "Usage data");
    await authenticatePage(page, auth.token);
    await page.goto("/settings?tab=preferences");
    const sounds = page.getByRole("checkbox", { name: "Interface sounds", exact: true });
    await expect(sounds).toBeVisible();
    await expect(page.getByText(/unavailable on this instance/)).toBeVisible();
    await expect(page.locator("#preferences-landing")).toHaveText(/New post/);
    await page.locator("#preferences-landing").click();
    await expect(page.getByRole("option")).toHaveText(["Home", "New post"]);
    await page.keyboard.press("Escape");

    await markHostedEdition(page);
    await page.reload();
    await expect(sounds).toBeVisible();
    await expect(page.getByText(/instance/i)).toHaveCount(0);
  });

  test("opening Ownership directly keeps the current workspace in the app shell", async ({
    page,
    request,
  }) => {
    const auth = await registerUser(request, `ownership-shell-${Date.now()}@example.com`);
    await createWorkspace(request, auth.token, "Ownership shell");
    await authenticatePage(page, auth.token);
    await page.goto("/settings?tab=ownership");

    await expect(page.getByRole("heading", { level: 1, name: "Ownership" })).toBeVisible();
    await expect(page.getByTestId("workspace-menu-trigger")).toContainText("Ownership shell");
  });

  test("workspace timezone and required client review survive a reload", async ({
    page,
    request,
  }) => {
    const auth = await registerUser(request, `workspace-review-${Date.now()}@example.com`);
    const workspace = await createWorkspace(request, auth.token, "Canadian workspace");
    await authenticatePage(page, auth.token);
    await page.goto(`/settings?tab=general&workspace=${workspace.id}`);

    const timezone = page.getByRole("button", { name: "Timezone", exact: true });
    const review = page.getByRole("checkbox", { name: "Require client review for every post" });
    const save = page.getByRole("button", { name: "Save changes", exact: true });
    const settingsPath = `/api/v1/workspaces/${workspace.id}/settings`;
    async function saveAndReload() {
      const saved = page.waitForResponse(
        (response) =>
          response.request().method() === "PATCH" && response.url().includes(settingsPath),
      );
      await save.click();
      expect((await saved).ok()).toBeTruthy();
      await page.reload();
    }

    for (const zone of [
      { id: "America/Halifax", label: /Halifax \(Atlantic Time\)/ },
      { id: "America/St_Johns", label: /St Johns \(Newfoundland Time\)/ },
    ]) {
      await timezone.click();
      await page.getByRole("option", { name: zone.label }).click();
      await review.setChecked(true);
      await saveAndReload();
      await expect(timezone).toHaveText(zone.label);
      await expect(review).toBeChecked();
      const settings = await request.get(settingsPath, {
        headers: { Authorization: `Bearer ${auth.token}` },
      });
      expect(settings.ok()).toBeTruthy();
      expect(await settings.json()).toMatchObject({
        timezone: zone.id,
        require_client_review: true,
      });
    }

    await review.uncheck();
    await saveAndReload();
    await expect(review).not.toBeChecked();
  });
});

test.describe("app branding", () => {
  const expect = baseExpect.configure({ timeout: 20000 });

  test("organization branding replaces PostCC when switched on and stays off public entry pages", async ({
    page,
    request,
  }) => {
    test.setTimeout(120_000);
    const { token } = await registerUser(request, `branding-${randomUUID()}@example.com`);
    const workspace = await createWorkspace(request, token, "Branding studio");
    await authenticatePage(page, token);
    await page.goto("/settings?tab=branding");
    const name = page.getByLabel("Name shown in the app", { exact: true });
    await expect(name).not.toHaveValue("");
    await name.fill("Studio Social");
    await page.getByLabel("Logo", { exact: true }).setInputFiles({
      name: "studio.png",
      mimeType: "image/png",
      buffer: await readFile("assets/brand/apple-touch-icon.png"),
    });
    await page.getByLabel("Use organization branding instead of PostCC", { exact: true }).check();
    await page.getByRole("button", { name: "Save changes", exact: true }).click();
    const brand = page.getByTestId("sidebar-home-brand");
    await expect(brand).toHaveAccessibleName("Studio Social home");
    // The calm sidebar shows the logo only; the brand name lives in the
    // accessible name and the document title.
    await expect(page).toHaveTitle("Branding · Settings - Studio Social");
    const logo = brand.locator("img");
    await expect(logo).toBeVisible();
    await expect(logo).toHaveAttribute("src", /\/app-branding\//);
    await assignBuiltInTheme(request, token, workspace.id, "dither-orange");
    await page.reload();
    await expect(brand).toHaveAccessibleName("Studio Social home");

    await page.goto("/draft-import");
    await expect(page.locator('head link[rel="icon"]')).toHaveAttribute(
      "href",
      /\/assets\/brand\/icon\.svg$/,
    );
    await expect(page).not.toHaveTitle(/Studio Social/);

    await page.goto("/settings?tab=branding");
    await page.getByLabel("Use organization branding instead of PostCC", { exact: true }).uncheck();
    await page.getByRole("button", { name: "Save changes", exact: true }).click();
    await expect(brand).toHaveAccessibleName("PostCC home");
    await expect(name).toHaveValue("Studio Social");

    await page.context().clearCookies();
    await page.goto("/login");
    await expect(page.locator('head link[rel="icon"]')).toHaveAttribute(
      "href",
      /\/assets\/brand\/icon\.svg$/,
    );
    await expect(page.getByText("Studio Social", { exact: true })).toHaveCount(0);
  });
});

test.describe("post imports", () => {
  test.use({ hasTouch: true });

  // A connected account and a stored external post keep this acceptance flow
  // independent of real provider credentials. Setting changes use the real API.
  test("account details offer imports only where the platform allows them", async ({
    page,
    request,
  }) => {
    const { token } = await registerUser(request, `post-imports-${randomUUID()}@example.com`);
    const workspace = await createWorkspace(request, token, "Imports acceptance");
    const accountID = randomUUID();
    const xID = randomUUID();
    const pinterestID = randomUUID();
    execute(`INSERT INTO social_accounts (id, workspace_id, slug, platform, account_id, account_username, access_token_encrypted, granted_scopes, is_active, created_at)
      VALUES ('${pinterestID}', '${workspace.id}', 'pinterest-imports', 'pinterest', '44', 'pin-owner', '\\x00', 'pins:read,boards:read,user_accounts:read', true, now()),
      ('${accountID}', '${workspace.id}', 'threads-imports', 'threads', '42', 'imports-owner', '\\x00', 'threads_basic', true, now()),
      ('${xID}', '${workspace.id}', 'x-imports', 'x', '43', 'x-owner', '\\x00', '', true, now());`);
    await authenticatePage(page, token);
    const errors: string[] = [];
    page.on("pageerror", (error) => errors.push(error.message));
    await page.emulateMedia({ reducedMotion: "reduce" });
    await page.goto("/settings?tab=accounts");
    const openDetails = async (id: string) => {
      await page
        .getByTestId(`account-card-${id}`)
        .getByRole("button", { name: /^Actions for/ })
        .click();
      await page.getByRole("menuitem", { name: "Account details", exact: true }).click();
    };
    await openDetails(accountID);
    const drawer = page.getByTestId("account-settings-drawer");
    const imports = drawer.getByRole("region", { name: "Imported posts" });
    await expect(imports).toBeVisible();
    const enable = imports.getByRole("button", { name: "Turn on", exact: true });
    const disable = imports.getByRole("button", { name: "Turn off", exact: true });
    const importedPost = imports.getByRole("link", {
      name: "A launch written directly on Threads.",
    });
    await expect(enable).toBeEnabled();
    await enable.focus();
    const saved = page.waitForResponse(
      (response) =>
        response.request().method() === "PUT" &&
        response.url().includes(`/${accountID}/post-imports`),
    );
    await page.keyboard.press("Enter");
    expect((await saved).status()).toBe(200);
    await expect(disable).toBeEnabled();
    execute(`INSERT INTO imported_posts (id, workspace_id, social_account_id, platform, provider_post_id, title, text, external_url, published_at, origin, first_seen_at, last_seen_at, created_at, updated_at)
      VALUES ('${randomUUID()}', '${workspace.id}', '${accountID}', 'threads', 'native-new', '', 'A launch written directly on Threads.', 'https://www.threads.net/@imports-owner/post/native-new', now(), 'external', now(), now(), now(), now());`);
    await page.keyboard.press("Escape");
    await page.reload();
    await openDetails(accountID);
    await expect(importedPost).toBeVisible();
    await disable.click();
    await expect(enable).toBeEnabled();
    await expect(importedPost).toBeVisible();
    await page.evaluate((value) => localStorage.setItem("mode-watcher-mode", value), "light");
    await page.emulateMedia({ colorScheme: "light", reducedMotion: "reduce" });
    await page.setViewportSize({ width: 1440, height: 900 });
    await page.reload();
    await openDetails(accountID);
    await expect(importedPost).toBeVisible();
    await expect(enable).toBeEnabled();
    expect(await page.evaluate(() => matchMedia("(pointer: coarse)").matches)).toBe(true);
    const bounds = await enable.boundingBox();
    expect(bounds?.height).toBeGreaterThanOrEqual(44);
    expect(bounds?.width).toBeGreaterThanOrEqual(44);

    await page.keyboard.press("Escape");
    // X costs money to read and Pinterest forbids copies: neither shows a
    // switch that cannot be used, for imports or for statistics.
    for (const id of [xID, pinterestID]) {
      const answered = page.waitForResponse((response) =>
        response.url().includes(`/${id}/post-imports`),
      );
      await openDetails(id);
      await answered;
      await expect(drawer.getByRole("button", { name: "Save", exact: false })).toBeVisible();
      await expect(imports).toHaveCount(0);
      if (id === pinterestID)
        await expect(drawer.getByRole("region", { name: "Optional features" })).toHaveCount(0);
      await page.keyboard.press("Escape");
    }
    expect(errors).toEqual([]);
  });
});

test("automatically detect lost publishing access and reconnect a Bluesky account without removing it", async ({
  page,
  request,
}) => {
  const { token } = await registerUser(request, `check-access-${randomUUID()}@example.com`);
  const workspace = await createWorkspace(request, token, "Launch studio");
  const account = randomUUID();
  execute(`INSERT INTO social_accounts (id,workspace_id,slug,platform,account_id,account_username,access_token_encrypted,is_active)
    VALUES ('${account}','${workspace.id}','launch','bluesky','${account}','studio.bsky.social','\\x00',true)`);
  await authenticatePage(page, token);
  const checks: string[] = [];
  page.on("request", (req) => {
    const url = new URL(req.url());
    if (/\/(provider-readiness|capabilities\/resolve)$/.test(url.pathname))
      checks.push(url.pathname);
  });
  await page.goto("/accounts");
  const card = page.getByTestId(`account-card-${account}`);
  await expect(card).toBeVisible();
  await expect(card.getByRole("button", { name: "Check publishing access" })).toHaveCount(0);
  await expect(card).toContainText("Reconnect this Bluesky account");
  expect(checks).toEqual(["/api/v1/provider-readiness"]);
  if (process.env.OPENPOST_CAPTURE_LINKS)
    await page.screenshot({
      path: "tmp/links-ux-mockups/account-recovery.png",
      animations: "disabled",
    });
  await card.getByRole("button", { name: "Reconnect account" }).click();
  await expect(page.getByRole("dialog").getByLabel("Handle")).toHaveValue("studio.bsky.social");
});

test("a draft publishing warning leads directly to the correct account repair", async ({
  page,
  request,
}) => {
  const { token } = await registerUser(request, `repair-draft-${randomUUID()}@example.com`);
  const workspace = await createWorkspace(request, token, "Launch studio");
  const account = randomUUID();
  execute(`INSERT INTO social_accounts (id,workspace_id,slug,platform,account_id,account_username,access_token_encrypted,is_active)
    VALUES ('${account}','${workspace.id}','launch','bluesky','${account}','studio.bsky.social','\\x00',true)`);
  const post = await createPublication(request, token, workspace.id, "Friday workshop", {
    renditions: [{ social_account_id: account }],
  });
  await authenticatePage(page, token);
  await page.setViewportSize({ width: 360, height: 800 });
  await page.goto(`/publications/${post.id}?workspace_id=${workspace.id}`);
  await page.getByTestId("composer-validation-control").click();
  const recovery = page.getByRole("link", {
    name: /studio.bsky.social.*Open account to reconnect/,
  });
  await expect(recovery).toBeVisible({ timeout: 5000 });
  await recovery.click();
  const drawer = page.getByTestId("account-settings-drawer");
  await expect(drawer).toBeVisible();
  await drawer.getByRole("button", { name: "Reconnect account" }).click();
  await expect(page.getByRole("dialog").getByLabel("Handle")).toHaveValue("studio.bsky.social");
});

test("platform grid separates sign-in from instance administration", async ({ page, request }) => {
  const email = `platforms-${randomUUID()}@example.com`;
  const { token } = await registerUser(request, email);
  execute(`UPDATE users SET is_admin = TRUE WHERE email = '${email}'`);
  await createWorkspace(request, token, "Launch studio");
  await authenticatePage(page, token);
  await page.setViewportSize({ width: 1280, height: 840 });
  await page.goto("/accounts");
  const list = page.getByTestId("provider-list");
  await expect(list).toBeVisible();
  await expect(page.getByRole("button", { name: /Set up Zernio|Manage Zernio/ })).toHaveCount(0);
  await expect(page.getByPlaceholder("Search platforms")).toHaveCount(0);
  const cards = list.locator(":scope > li");
  const top = await cards.evaluateAll((els) => els.map((e) => e.getBoundingClientRect().top));
  expect(top.filter((t) => t === top[0])).toHaveLength(2);
  for (const width of [1280, 390, 320]) {
    await page.setViewportSize({ width, height: 844 });
    await expect.poll(() => list.evaluate((e) => e.scrollWidth <= e.clientWidth)).toBe(true);
    if (process.env.OPENPOST_CAPTURE_LINKS)
      await page.screenshot({
        path: `tmp/ux-review/accounts-${width}.png`,
        animations: "disabled",
      });
  }
  await page.setViewportSize({ width: 1280, height: 840 });
  await page.goto("/settings?tab=configuration");
  await page.getByRole("tab", { name: "Provider apps" }).click();
  const setup = page.getByRole("button", { name: "Set up Zernio" });
  await expect(setup).toBeVisible();
  if (process.env.OPENPOST_CAPTURE_LINKS)
    await page.screenshot({ path: "tmp/ux-review/provider-apps.png", animations: "disabled" });
  await setup.click();
  await expect(page.getByRole("dialog").getByLabel("Zernio API key")).toBeVisible();
});

test("the hosted accounts page links the privacy policy before connecting", async ({
  page,
  request,
}) => {
  const { token } = await registerUser(request, `privacy-${randomUUID()}@example.com`);
  await createWorkspace(request, token, "Launch studio");
  await markHostedEdition(page);
  await authenticatePage(page, token, { interfaceMode: "simple" });
  await page.goto("/accounts");
  await expect(page.getByTestId("provider-list")).toBeVisible();
  // Platform reviews ask that what we do with their data can be read before signing in there.
  await expect(page.getByRole("link", { name: "How we use platform data" })).toHaveAttribute(
    "href",
    "https://getpostcc.com/privacy/",
  );
});

test("queue email reminders stay off when delivery is unavailable", async ({ page, request }) => {
  const { token } = await registerUser(request, `quiet-email-${randomUUID()}@example.com`);
  await createWorkspace(request, token, "Quiet inbox");
  await authenticatePage(page, token);
  await page.route("**/api/v1/notifications/preferences", async (route) => {
    const response = await route.fetch();
    await route.fulfill({ response, json: { ...(await response.json()), email_available: false } });
  });
  await page.goto("/inbox/notifications?status=all");
  await expect(
    page.getByRole("heading", { name: "No notifications match this filter" }),
  ).toBeVisible();
  await page.goto("/settings?tab=notifications");
  await expect(
    page.getByRole("checkbox", { name: "Email me when the queue is running low" }),
  ).toBeDisabled();
  await expect(
    page.getByRole("checkbox", { name: "Email me when the queue is empty" }),
  ).toBeDisabled();
});
