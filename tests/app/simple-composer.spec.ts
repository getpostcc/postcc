import { randomUUID } from "node:crypto";
import { readFile } from "node:fs/promises";
import type { components } from "@openpost/api-contract";
import { expect, test, type Page, type Route } from "@playwright/test";
import {
  authenticatePage,
  createPublication,
  createWorkspace,
  markHostedEdition,
  registerUser,
} from "./helpers";
import { execute } from "./database";

type Setting = components["schemas"]["SettingDefinition"];

/** What the server says about a YouTube account that can post: it asks for a title. */
async function answerForYouTube(page: Page, youtube: string) {
  const title: Setting = {
    key: "title",
    type: "text",
    scope: "destination",
    control: "text",
    group: "content",
    label: "Title",
    message_key: "",
    required: true,
    constraints: { max_length: 100 },
  };
  await page.route("**/api/v1/capabilities/resolve", (route) =>
    route.fulfill({
      json: {
        accounts: [
          {
            account_id: youtube,
            provider: "youtube",
            profile: "video_post",
            output_profile: "youtube.video",
            segment_strategy: "native",
            compatible: true,
            text_limit: 5000,
            media: { min_count: 0, max_count: 1, allowed_mimes: [] },
            settings: [title],
            setting_groups: [{ key: "content", label: "Content", settings: [title] }],
            issues: [],
            active_constraints: {},
            immediate_readiness: { state: "healthy", publishable: true },
            scheduled_readiness: { state: "healthy", publishable: true },
          },
        ],
      },
    }),
  );
}

/** Counts how often confetti is thrown, from the next page load on. */
async function countConfetti(page: Page) {
  await page.addInitScript(() => {
    const counter = window as Window & { confettiThrown?: number };
    counter.confettiThrown = 0;
    new MutationObserver(() => {
      if (document.documentElement.dataset.celebrating) counter.confettiThrown! += 1;
    }).observe(document, { subtree: true, attributeFilter: ["data-celebrating"] });
  });
  return () => page.evaluate(() => (window as Window & { confettiThrown?: number }).confettiThrown);
}

/** What the server says about Bluesky accounts that can post at once and later. */
async function answerForBluesky(page: Page, ...accounts: string[]) {
  await page.route("**/api/v1/capabilities/resolve", (route) =>
    route.fulfill({
      json: {
        accounts: accounts.map((account_id) => ({
          account_id,
          provider: "bluesky",
          profile: "short_text",
          output_profile: "bluesky.post",
          segment_strategy: "native",
          compatible: true,
          text_limit: 300,
          media: { min_count: 0, max_count: 4, allowed_mimes: [] },
          settings: [],
          setting_groups: [],
          issues: [],
          active_constraints: {},
          immediate_readiness: { state: "healthy", publishable: true },
          scheduled_readiness: { state: "healthy", publishable: true },
        })),
      },
    }),
  );
}

test.describe("simple publish page", () => {
  // Route the mocked capability request through Playwright on every navigation.
  test.use({ serviceWorkers: "block" });

  test("fills one post from top to bottom for two accounts", async ({ page, request }) => {
    test.setTimeout(60_000);
    const auth = await registerUser(request, `simple-composer-${randomUUID()}@example.com`);
    const workspace = await createWorkspace(request, auth.token, "Simple publish");
    const youtube = randomUUID();
    const bluesky = randomUUID();
    for (const [id, platform] of [
      [youtube, "youtube"],
      [bluesky, "bluesky"],
    ])
      execute(
        `INSERT INTO social_accounts (id,workspace_id,slug,platform,account_id,account_username,access_token_encrypted,is_active) VALUES ('${id}','${workspace.id}','simple-${id}','${platform}','${id}','studio','\\x00',true);`,
      );
    const title: Setting = {
      key: "title",
      type: "text",
      scope: "destination",
      control: "text",
      group: "content",
      label: "Title",
      message_key: "",
      required: true,
      constraints: { max_length: 100 },
    };
    const privacy: Setting = {
      key: "privacy",
      type: "select",
      scope: "destination",
      control: "select",
      group: "visibility",
      label: "Privacy",
      message_key: "",
      required: true,
      options: ["public", "private"],
    };
    const madeForKids: Setting = {
      key: "self_declared_made_for_kids",
      type: "boolean",
      scope: "destination",
      control: "optional_boolean",
      group: "disclosure",
      label: "Made for kids",
      message_key: "",
      required: false,
    };
    // The server reports a required setting as an issue until the author fills it in.
    await page.route("**/api/v1/capabilities/resolve", (route) => {
      const chosen = route.request().postDataJSON().account_settings?.[youtube]?.privacy;
      return route.fulfill({
        json: {
          accounts: [
            {
              account_id: youtube,
              provider: "youtube",
              profile: "video_post",
              output_profile: "youtube.video",
              segment_strategy: "native",
              compatible: true,
              text_limit: 5000,
              media: { min_count: 0, max_count: 1, allowed_mimes: [] },
              settings: [title, privacy, madeForKids],
              setting_groups: [
                { key: "content", label: "Content", settings: [title, privacy] },
                { key: "disclosure", label: "Disclosure", settings: [madeForKids] },
              ],
              issues: chosen
                ? []
                : [
                    {
                      severity: "error",
                      code: "setting_required",
                      field: "privacy",
                      provider: "youtube",
                      message: "Choose who can see the video",
                      fallback_message: "Choose who can see the video",
                    },
                  ],
              active_constraints: {},
              immediate_readiness: { state: "healthy", publishable: true },
              scheduled_readiness: { state: "healthy", publishable: true },
            },
            {
              account_id: bluesky,
              provider: "bluesky",
              profile: "short_text",
              output_profile: "bluesky.post",
              segment_strategy: "native",
              compatible: true,
              text_limit: 300,
              media: { min_count: 0, max_count: 4, allowed_mimes: [] },
              settings: [],
              setting_groups: [],
              issues: [],
              active_constraints: {},
              immediate_readiness: { state: "healthy", publishable: true },
              scheduled_readiness: { state: "healthy", publishable: true },
            },
          ],
        },
      });
    });
    await page.setViewportSize({ width: 1280, height: 900 });
    await authenticatePage(page, auth.token, { interfaceMode: "simple" });
    await page.goto("/");

    const form = page.getByTestId("simple-composer");
    await expect(form).toBeVisible();
    // The page has its own tabs, not the full editor's row of account tabs.
    await expect(page.locator('[id^="composer-destination-"]')).toHaveCount(0);
    const tabs = form.getByTestId("simple-composer-tabs");

    const chips = form.getByTestId("simple-composer-accounts").getByRole("button", {
      pressed: true,
    });
    for (const id of [youtube, bluesky]) {
      const chip = page.locator(`#simple-composer-account-${id}`);
      if ((await chip.getAttribute("aria-pressed")) !== "true") await chip.click();
    }
    await expect(chips).toHaveCount(2);

    // Before anything is written, the page says where to start instead of listing faults.
    const primary = page.getByTestId("simple-composer-primary");
    await expect(primary).toBeDisabled();
    await expect(page.getByTestId("simple-composer-blocked")).toBeEmpty();
    // The accounts are chosen already, so it asks only for what is missing.
    await expect(page.getByTestId("simple-composer-status")).toHaveText(
      "Add a photo, video or text.",
    );

    await page.locator("#simple-composer-title").fill("Launch trailer");
    await page.getByRole("textbox", { name: "Post text", exact: true }).fill("Out now.");
    await page.waitForURL(/\/publications\/[0-9a-f-]{36}/);
    const path = `/api/v1/publications/${new URL(page.url()).pathname.split("/").pop()}`;
    const read = async () =>
      (await request.get(path, { headers: { Authorization: `Bearer ${auth.token}` } })).json();
    await expect.poll(async () => (await read()).source_text).toBe("Out now.");
    await expect
      .poll(
        async () =>
          (await read()).renditions.find(
            (rendition: { social_account_id: string }) => rendition.social_account_id === youtube,
          )?.settings?.title,
      )
      .toBe("Launch trailer");

    // The platform's required field sits on the page under the platform's own name.
    const platform = page.getByTestId(`simple-composer-platform-${youtube}`);
    await expect(platform.locator("label", { hasText: "Privacy" })).toHaveText(
      /^\s*Privacy\s*\*\s*$/,
    );
    await expect(platform.locator("#simple-composer-title, [id$='-title']")).toHaveCount(0);

    // What is missing is written under its field and marked on the platform's tab, and the
    // bar beside the publish button moves to it.
    const select = page.locator(`#required-${youtube}-privacy`);
    const fault = page.locator(`#required-${youtube}-privacy-fault`);
    await expect(fault).toHaveText(/Choose who can see the video/);
    await expect(select).toHaveAttribute("aria-describedby", await fault.getAttribute("id"));
    await expect(tabs.getByRole("tab", { name: "YouTube, 1 issue", exact: true })).toBeVisible();
    const status = page.getByTestId("simple-composer-status");
    await status.getByRole("button", { name: "Go to it", exact: true }).click();
    await expect(select).toBeFocused();
    await expect(primary).toBeDisabled();
    await select.click();
    await page.getByRole("option", { name: /private/i }).click();
    await expect(primary).toBeEnabled();
    await expect(primary).toHaveText("Publish now");
    await expect(fault).toHaveCount(0);
    await expect(status).toHaveText("Ready to post.");

    // A platform's tab shows that platform alone: its preview, its settings, its text.
    const preview = page.getByTestId("simple-composer-preview");
    const scope = page.getByTestId("simple-composer-text-scope");
    const text = page.getByRole("textbox", { name: "Post text", exact: true });
    await expect(tabs.getByRole("tab", { selected: true })).toHaveText("All");
    await tabs.getByRole("tab", { name: "Bluesky", exact: true }).click();
    await expect(preview).toContainText("Preview · Bluesky");
    await expect(platform).toHaveCount(0);
    // It keeps the shared text until the author asks to write its own.
    await expect(scope).toContainText("Same text as All.");
    await scope.getByRole("button", { name: "Write its own", exact: true }).click();
    await text.fill("Out now on Bluesky.");
    await expect(scope).toContainText("Changes here apply to Bluesky only.");
    await expect(preview).toContainText("Out now on Bluesky.");
    await tabs.getByRole("tab", { name: "All", exact: true }).click();
    await expect(text).toContainText("Out now.");
    await expect(text).not.toContainText("Bluesky");
    await expect.poll(async () => (await read()).source_text).toBe("Out now.");
    // Going back to the shared text is one step, on the platform's tab.
    await tabs.getByRole("tab", { name: "Bluesky", exact: true }).click();
    await expect(text).toContainText("Out now on Bluesky.");
    await scope.getByRole("button", { name: "Use shared", exact: true }).click();
    await expect(scope).toContainText("Same text as All.");
    await expect(text).not.toContainText("Bluesky");
    await tabs.getByRole("tab", { name: "All", exact: true }).click();

    // YouTube's API terms (9.1) ask that a video can be marked as made for kids before it is
    // uploaded, so the choice is on the page. Nobody answers it for the author.
    const kids = page.locator(`#simple-setting-${youtube}-self_declared_made_for_kids`);
    await expect(kids).toHaveText("Not specified");
    await kids.click();
    await page.getByRole("option", { name: "No", exact: true }).click();
    await expect
      .poll(
        async () =>
          (await read()).renditions.find(
            (rendition: { social_account_id: string }) => rendition.social_account_id === youtube,
          )?.settings?.self_declared_made_for_kids,
      )
      .toBe(false);

    // Choosing a time is one of three ways to post, at the bottom of the form.
    await page.getByRole("radio", { name: /Schedule for later/ }).click();
    await expect(primary).toHaveText("Choose a time");
    await primary.click();
    await expect(page.getByTestId("schedule-dialog-shell")).toBeVisible();
    await page.keyboard.press("Escape");

    // Both layouts edit the same draft.
    await page.getByTestId("simple-composer-open-full").click();
    await expect(form).toHaveCount(0);
    await expect(page.locator("#composer-destination-all")).toBeVisible();
    await expect(page.getByRole("textbox", { name: "Post text", exact: true })).toContainText(
      "Out now.",
    );
    await page.getByTestId("simple-composer-return").getByRole("button").click();
    await expect(page.locator("#simple-composer-title")).toHaveValue("Launch trailer");

    // On a phone the publish button stays in view while the form scrolls.
    await page.setViewportSize({ width: 390, height: 800 });
    await expect(primary).toBeInViewport({ ratio: 1 });
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(
      390,
    );
  });

  test("keeps the title open while a draft saves in the background", async ({ page, request }) => {
    const auth = await registerUser(request, `simple-title-${randomUUID()}@example.com`);
    const workspace = await createWorkspace(request, auth.token, "Slow saves");
    const youtube = randomUUID();
    execute(
      `INSERT INTO social_accounts (id,workspace_id,slug,platform,account_id,account_username,access_token_encrypted,is_active) VALUES ('${youtube}','${workspace.id}','simple-${youtube}','youtube','${youtube}','studio','\\x00',true);`,
    );
    await answerForYouTube(page, youtube);
    await authenticatePage(page, auth.token, { interfaceMode: "simple" });
    await page.goto("/");
    const chip = page.locator(`#simple-composer-account-${youtube}`);
    await expect(chip).toBeVisible();
    if ((await chip.getAttribute("aria-pressed")) !== "true") await chip.click();

    await page.getByRole("textbox", { name: "Video description", exact: true }).fill("Out now.");
    await page.waitForURL(/\/publications\/[0-9a-f-]{36}/);
    const path = `/api/v1/publications/${new URL(page.url()).pathname.split("/").pop()}`;

    // Every save waits until the test lets it through.
    let release = () => {};
    let held = 0;
    await page.route(`**${path}*`, async (route) => {
      if (!["POST", "PUT", "PATCH"].includes(route.request().method())) return route.fallback();
      held++;
      await new Promise<void>((resolve) => (release = resolve));
      await route.fallback();
    });
    const title = page.locator("#simple-composer-title");
    await title.click();
    await page.keyboard.type("The Last");
    await expect.poll(() => held).toBe(1);
    await page.keyboard.type(" Ferry");
    await expect(title).toBeFocused();
    await expect(title).toHaveValue("The Last Ferry");

    release();
    await expect.poll(() => held).toBe(2);
    release();
    await page.unrouteAll({ behavior: "wait" });
    await expect
      .poll(async () => {
        const draft = await (
          await request.get(path, { headers: { Authorization: `Bearer ${auth.token}` } })
        ).json();
        return draft.renditions?.[0]?.settings?.title;
      })
      .toBe("The Last Ferry");
  });

  test("a video one account cannot take names the sizes, and the rest can go without it", async ({
    page,
    request,
  }) => {
    const auth = await registerUser(request, `simple-size-${randomUUID()}@example.com`);
    const workspace = await createWorkspace(request, auth.token, "Two sizes");
    const [youtube, discord] = [randomUUID(), randomUUID()];
    for (const [id, platform] of [
      [youtube, "youtube"],
      [discord, "discord"],
    ])
      execute(
        `INSERT INTO social_accounts (id,workspace_id,slug,platform,account_id,account_username,access_token_encrypted,is_active) VALUES ('${id}','${workspace.id}','simple-${id}','${platform}','${id}','studio','\\x00',true);`,
      );
    // The server itself judges Discord. YouTube is not set up on it, so it answers as if it were.
    await page.route("**/api/v1/capabilities/resolve", async (route) => {
      const response = await route.fetch();
      const answer = await response.json();
      for (const account of answer.accounts)
        if (account.account_id === youtube)
          Object.assign(account, {
            issues: [],
            unavailable_reason: "",
            immediate_readiness: { state: "healthy", publishable: true },
            scheduled_readiness: { state: "healthy", publishable: true },
          });
      await route.fulfill({ response, json: answer });
    });
    await page.setViewportSize({ width: 390, height: 844 });
    await authenticatePage(page, auth.token, { interfaceMode: "simple" });
    await page.goto("/");
    const chips = [youtube, discord].map((id) => page.locator(`#simple-composer-account-${id}`));
    for (const chip of chips) {
      await expect(chip).toBeVisible();
      if ((await chip.getAttribute("aria-pressed")) !== "true") await chip.click();
    }
    // A real video, made as large as a phone's with empty room at its end.
    const video = await readFile(
      new URL("./fixtures/product-screenshots/study-sos-demo.mp4", import.meta.url),
    );
    const room = Buffer.alloc(11_000_000 - video.length);
    room.writeUInt32BE(room.length);
    room.write("free", 4, "latin1");
    await page
      .locator('input[type="file"]')
      .first()
      .setInputFiles({
        name: "phone.mp4",
        mimeType: "video/mp4",
        buffer: Buffer.concat([video, room]),
      });

    // Said beside the video, before anyone presses Publish.
    const problem = page
      .getByTestId("simple-composer-problems")
      .filter({ hasText: "The video is 11 MB; this account takes at most 10.4 MB." });
    await expect(problem).toContainText("Discord");
    await expect(problem).toContainText("put a YouTube link in the text");
    const primary = page.getByTestId("simple-composer-primary");
    await expect(primary).toBeDisabled();

    await problem.getByRole("button", { name: /^Leave out .*Discord/ }).click();
    await expect(problem).toHaveCount(0);
    await expect(chips[0]!).toHaveAttribute("aria-pressed", "true");
    await expect(chips[1]!).toHaveAttribute("aria-pressed", "false");
    await expect(primary).toBeEnabled();
    // One account left: nothing to leave out any more.
    await expect(page.getByTestId("simple-composer-leave-out")).toHaveCount(0);
  });

  test("translates the text and the title together and can undo it", async ({ page, request }) => {
    const auth = await registerUser(request, `simple-translate-${randomUUID()}@example.com`);
    const workspace = await createWorkspace(request, auth.token, "Two languages");
    const youtube = randomUUID();
    execute(
      `INSERT INTO social_accounts (id,workspace_id,slug,platform,account_id,account_username,access_token_encrypted,is_active) VALUES ('${youtube}','${workspace.id}','simple-${youtube}','youtube','${youtube}','studio','\\x00',true);`,
    );
    await answerForYouTube(page, youtube);
    // The test server has no AI model; this stands in for the translation it would return.
    const japanese: Record<string, string> = {
      "Out now.": "配信開始。",
      "Launch trailer": "ローンチトレーラー",
    };
    const asked: Array<{ language: string; fields: Array<Record<string, unknown>> }> = [];
    let refuse = false;
    await page.route("**/api/v1/publication-builds/config", (route) =>
      route.fulfill({ json: { available: true } }),
    );
    await page.route("**/api/v1/post-builder/translate", (route) => {
      if (refuse)
        return route.fulfill({
          status: 402,
          contentType: "application/problem+json",
          json: {
            status: 402,
            title: "Payment Required",
            detail: "Monthly AI limit reached: this plan includes 20 AI actions a month.",
          },
        });
      const body = route.request().postDataJSON();
      asked.push(body);
      return route.fulfill({
        json: {
          model: "test",
          fields: body.fields.map((field: { key: string; text: string }) => ({
            key: field.key,
            text: japanese[field.text] ?? field.text,
          })),
        },
      });
    });
    await page.setViewportSize({ width: 1280, height: 900 });
    await authenticatePage(page, auth.token, { interfaceMode: "simple" });
    await page.goto("/");

    const chip = page.locator(`#simple-composer-account-${youtube}`);
    await expect(chip).toBeVisible();
    if ((await chip.getAttribute("aria-pressed")) !== "true") await chip.click();
    const translate = page.getByTestId("composer-translate");
    // An empty post has nothing to translate.
    await expect(translate).toBeDisabled();

    const titleField = page.locator("#simple-composer-title");
    // With only a video account chosen, the text is the video's description.
    const text = page.getByRole("textbox", { name: "Video description", exact: true });
    await titleField.fill("Launch trailer");
    await text.fill("Out now.");
    await page.waitForURL(/\/publications\/[0-9a-f-]{36}/);
    const path = `/api/v1/publications/${new URL(page.url()).pathname.split("/").pop()}`;
    const saved = async () => {
      const draft = await (
        await request.get(path, { headers: { Authorization: `Bearer ${auth.token}` } })
      ).json();
      return [draft.source_text, draft.renditions?.[0]?.settings?.title];
    };
    await expect.poll(saved).toEqual(["Out now.", "Launch trailer"]);

    await translate.click();
    await page.getByRole("menuitem", { name: "Japanese", exact: true }).click();
    await expect(text).toContainText("配信開始。");
    await expect(titleField).toHaveValue("ローンチトレーラー");
    // One request carries both, each with the length it has to fit.
    expect(asked).toHaveLength(1);
    expect(asked[0]?.language).toBe("ja");
    expect(asked[0]?.fields).toEqual([
      { key: "f0", text: "Out now.", max_characters: 5000 },
      { key: "f1", text: "Launch trailer", max_characters: 100 },
    ]);
    await expect.poll(saved).toEqual(["配信開始。", "ローンチトレーラー"]);

    // Undo puts both back and saves them.
    await page.getByRole("button", { name: "Undo", exact: true }).click();
    await expect(text).toContainText("Out now.");
    await expect(titleField).toHaveValue("Launch trailer");
    await expect.poll(saved).toEqual(["Out now.", "Launch trailer"]);

    // A plan's monthly AI limit is said in words, and the post stays as it was.
    refuse = true;
    await translate.click();
    await page.getByRole("menuitem", { name: "Korean", exact: true }).click();
    await expect(
      page.getByText("Monthly AI limit reached: this plan includes 20 AI actions a month."),
    ).toBeVisible();
    await expect(titleField).toHaveValue("Launch trailer");
  });

  // TikTok audits the posting page against "Required UX Implementation in Your
  // App" of its Content Sharing Guidelines:
  // https://developers.tiktok.com/doc/content-sharing-guidelines
  // The settings, rules and wording below are the server's own; the test only
  // stands in for TikTok's answer about this creator.
  test("the hosted service starts a trial on what can be connected now", async ({
    page,
    request,
  }) => {
    const auth = await registerUser(request, `simple-hosted-${randomUUID()}@example.com`);
    const workspace = await createWorkspace(request, auth.token, "Hosted trial");
    await page.setViewportSize({ width: 390, height: 844 });
    await markHostedEdition(page);
    let open = ["youtube", "discord", "bluesky", "mastodon"];
    await page.route("**/api/v1/accounts/providers?**", (route) =>
      route.fulfill({
        json: [
          ...["bluesky", "discord", "facebook", "instagram", "linkedin", "mastodon"],
          ...["pinterest", "telegram", "threads", "tiktok", "x", "youtube"],
        ].map((platform) => ({
          platform,
          auth_mode: "oauth",
          status: open.includes(platform) ? "available" : "needs_configuration",
          configured: open.includes(platform),
          readiness: open.includes(platform)
            ? { state: "healthy", connectable: true, publishable: true }
            : { state: "needs_configuration", connectable: false },
        })),
      }),
    );
    await authenticatePage(page, auth.token, { interfaceMode: "simple" });
    await page.goto("/");
    const platforms = page.getByTestId("simple-composer-trial-platforms").getByRole("button");
    await expect(platforms).toHaveText([
      "YouTube",
      "Bluesky",
      "Discord",
      "Mastodon",
      // TikTok is not supported there, so nothing says that it will open.
      ...["Instagram", "Facebook", "X", "Threads", "LinkedIn"].map(
        (name) => new RegExp(`^\\s*${name}\\s+· Coming later\\s*$`),
      ),
    ]);
    const marked = page
      .getByTestId("simple-composer-trial-platforms")
      .getByRole("button", { pressed: true });
    await expect(marked).toHaveText(["YouTube"]);

    // One that is not open can still be looked at, and says so while it is marked.
    await platforms.filter({ hasText: "Instagram" }).click();
    await expect(marked).toHaveText(["YouTube", /Instagram\s+· Coming later/]);

    // The same window as always says the same about it.
    await page.getByTestId("simple-composer-primary").click();
    const connect = page.getByTestId("composer-connect-dialog");
    await expect(connect.getByText("Coming later").first()).toBeVisible();

    // Somebody who marked TikTok while the list still had it is rid of it: it could
    // not be taken back any more.
    await page.evaluate(
      (key) => localStorage.setItem(key, "tiktok,discord"),
      `postcc-trial-platforms:${workspace.id}`,
    );
    await page.goto("/");
    await expect(marked).toHaveText(["Discord"]);

    // The day one opens, the list follows by itself; so does TikTok, for whom it is open.
    open = [...open, "tiktok"];
    await page.evaluate(() => localStorage.clear());
    await authenticatePage(page, auth.token, { interfaceMode: "simple" });
    await page.goto("/");
    await expect(marked).toHaveText(["YouTube", "TikTok"]);
  });

  test("a video that is sent says it is being checked, and its name is there once", async ({
    page,
    request,
  }) => {
    const auth = await registerUser(request, `simple-checking-${randomUUID()}@example.com`);
    await createWorkspace(request, auth.token, "Checking a video");
    await authenticatePage(page, auth.token, { interfaceMode: "simple" });
    // The server takes its time after the last byte.
    let answer = () => {};
    const checked = new Promise<void>((resolve) => (answer = resolve));
    await page.route(/\/media\/upload-session\/[^/]+\/complete/, async (route) => {
      await checked;
      await route.continue();
    });
    await page.goto("/");
    const chooser = page.waitForEvent("filechooser");
    await page.getByTestId("simple-composer-add-media").click();
    await (await chooser).setFiles("tests/app/fixtures/product-screenshots/study-sos-demo.mp4");
    const upload = page.getByTestId("composer-paste-upload");
    await expect(upload.getByText("Checking video", { exact: true })).toBeVisible();
    await expect(upload.getByRole("progressbar")).toHaveAttribute("aria-valuenow", "85");
    await expect(upload.getByText("study-sos-demo.mp4")).toHaveCount(1);
    await expect(upload).not.toContainText(/Upload|%/);
    answer();
    await expect(upload).toHaveCount(0, { timeout: 20_000 });
  });

  test("a workspace without accounts drafts a post and previews it before connecting", async ({
    page,
    request,
  }) => {
    const auth = await registerUser(request, `simple-trial-${randomUUID()}@example.com`);
    const workspace = await createWorkspace(request, auth.token, "Try first");
    await page.setViewportSize({ width: 1280, height: 900 });
    await authenticatePage(page, auth.token, { interfaceMode: "simple" });
    await page.goto("/");

    const form = page.getByTestId("simple-composer");
    const platforms = form.getByTestId("simple-composer-trial-platforms");
    const platform = (name: string) => platforms.getByRole("button", { name, exact: true });
    // The short-video trio is marked to begin with, and the preview opens on the first of them.
    await expect(platforms.getByRole("button", { pressed: true })).toHaveText([
      "YouTube",
      "TikTok",
      "Instagram",
    ]);
    const preview = page.getByTestId("simple-composer-preview");
    const previewAs = preview.getByRole("button", { name: "Preview as" });
    await expect(previewAs).toHaveText(/YouTube/);
    // The identity is a stand-in and says so.
    await expect(preview.getByText("Sample", { exact: true })).toBeVisible();

    // Writing saves a draft without any destination.
    await page.getByRole("textbox", { name: "Post text", exact: true }).fill("Harbour at dawn.");
    await page.waitForURL(/\/publications\/[0-9a-f-]{36}/);
    const id = new URL(page.url()).pathname.split("/").pop();
    const read = async () =>
      (
        await request.get(`/api/v1/publications/${id}`, {
          headers: { Authorization: `Bearer ${auth.token}` },
        })
      ).json();
    await expect.poll(async () => (await read()).source_text).toBe("Harbour at dawn.");
    expect((await read()).renditions ?? []).toHaveLength(0);
    await expect(preview.getByText("Harbour at dawn.").first()).toBeVisible();

    // The marked platforms decide what can be previewed, and the choice stays on this device.
    await platform("YouTube").click();
    await expect(previewAs).toHaveText(/TikTok/);
    await platform("Bluesky").click();
    await platform("TikTok").click();
    await platform("Instagram").click();
    // With one platform left there is nothing to choose between.
    await expect(previewAs).toHaveCount(0);
    await expect(preview.getByText("Preview · Bluesky", { exact: true })).toBeVisible();
    await page.reload();
    await expect(platforms.getByRole("button", { pressed: true })).toHaveText(["Bluesky"]);
    await expect(preview.getByText("Harbour at dawn.").first()).toBeVisible();

    // Publishing leads to connecting an account instead of a disabled button.
    const primary = page.getByTestId("simple-composer-primary");
    await expect(primary).toHaveText("Connect an account to publish");
    // With text written, the bar says what is left: an account, not more content.
    await expect(page.getByTestId("simple-composer-status")).toHaveText(
      "Connect an account to post it.",
    );
    // Saving does not ask for an account that is not there to choose.
    await form.getByRole("button", { name: "Save draft", exact: true }).click();
    await expect(page.getByText("Draft saved", { exact: true })).toBeVisible();
    await expect(form.getByText("Choose at least one account.")).toHaveCount(0);
    await primary.click();
    await expect(page.getByTestId("composer-connect-dialog")).toBeVisible();
    await page.keyboard.press("Escape");

    // Once the workspace has an account the page is the ordinary one again.
    execute(
      `INSERT INTO social_accounts (id,workspace_id,slug,platform,account_id,account_username,access_token_encrypted,is_active) VALUES ('${randomUUID()}','${workspace.id}','trial-done','bluesky','did:plc:trial','studio','\\x00',true);`,
    );
    await page.reload();
    await expect(form.getByTestId("simple-composer-accounts").getByRole("button")).not.toHaveCount(
      0,
    );
    await expect(platforms).toHaveCount(0);
    await expect(primary).not.toHaveText("Connect an account to publish");
  });

  test("Select all marks every account the plan covers, and pressing again clears them", async ({
    page,
    request,
  }) => {
    const auth = await registerUser(request, `simple-select-all-${randomUUID()}@example.com`);
    const workspace = await createWorkspace(request, auth.token, "Select all");
    const first = randomUUID();
    const second = randomUUID();
    const paused = randomUUID();
    for (const [id, platform] of [
      [first, "bluesky"],
      [second, "mastodon"],
      [paused, "bluesky"],
    ])
      execute(
        `INSERT INTO social_accounts (id,workspace_id,slug,platform,account_id,account_username,access_token_encrypted,is_active) VALUES ('${id}','${workspace.id}','all-${id}','${platform}','${id}','studio','\\x00',true);`,
      );
    // The plan covers two of the three accounts.
    await page.route(/\/api\/v1\/accounts\?/, async (route) => {
      const response = await route.fetch();
      const accounts: components["schemas"]["AccountResponse"][] = await response.json();
      await route.fulfill({
        json: accounts.map((account) =>
          account.id === paused
            ? { ...account, paused_by_plan: true, paused_reason: "account_limit" }
            : account,
        ),
      });
    });
    await page.setViewportSize({ width: 1280, height: 900 });
    await authenticatePage(page, auth.token, { interfaceMode: "simple" });
    await page.goto("/");

    const form = page.getByTestId("simple-composer");
    const chips = form.getByTestId("simple-composer-accounts");
    const pressed = chips.getByRole("button", { pressed: true });
    const toggle = form.getByTestId("simple-composer-select-all");
    const pausedChip = page.locator(`#simple-composer-account-${paused}`);
    await expect(pausedChip).toBeVisible();
    // A paused account says so and cannot be put on the post.
    await expect(pausedChip.getByTestId("simple-composer-account-paused")).toHaveText("Paused");
    await expect(pausedChip).toBeDisabled();
    await expect(pausedChip).toHaveAttribute(
      "title",
      "Paused: more accounts are connected than the plan includes.",
    );

    // Start from nothing chosen, whatever the page chose by itself.
    await expect(toggle).toHaveText(/^(Select all|Deselect all)$/);
    if ((await toggle.textContent())?.trim() === "Deselect all") await toggle.click();
    for (const chip of await pressed.all()) await chip.click();
    await expect(pressed).toHaveCount(0);
    await expect(toggle).toHaveText("Select all");

    await toggle.click();
    await expect(pressed).toHaveCount(2);
    await expect(page.locator(`#simple-composer-account-${first}`)).toHaveAttribute(
      "aria-pressed",
      "true",
    );
    await expect(page.locator(`#simple-composer-account-${second}`)).toHaveAttribute(
      "aria-pressed",
      "true",
    );
    await expect(pausedChip).toHaveAttribute("aria-pressed", "false");
    // Both accounts get their tab beside All.
    await expect(form.getByTestId("simple-composer-tabs").getByRole("tab")).toHaveCount(3);

    // The same button takes them all off again.
    await expect(toggle).toHaveText("Deselect all");
    await toggle.click();
    await expect(pressed).toHaveCount(0);
    await expect(toggle).toHaveText("Select all");
    await expect(form.getByTestId("simple-composer-tabs")).toHaveCount(0);
  });

  test("keeps TikTok's interaction, disclosure and declaration rules on the page", async ({
    page,
    request,
  }) => {
    test.setTimeout(60_000);
    const auth = await registerUser(request, `simple-tiktok-${randomUUID()}@example.com`);
    const workspace = await createWorkspace(request, auth.token, "Simple TikTok");
    const tiktok = randomUUID();
    execute(
      `INSERT INTO social_accounts (id,workspace_id,slug,platform,account_id,account_username,access_token_encrypted,is_active) VALUES ('${tiktok}','${workspace.id}','simple-${tiktok}','tiktok','${tiktok}','studio','\\x00',true);`,
    );
    const headers = { Authorization: `Bearer ${auth.token}` };
    const catalogue = await (await request.get("/api/v1/capabilities", { headers })).json();
    const video = catalogue.capabilities.find(
      (capability: { provider: string; profile: string }) =>
        capability.provider === "tiktok" && capability.profile === "short_video",
    );
    const stitchOff = "Stitch is turned off in this account's TikTok settings.";
    const choiceRequired =
      "You need to indicate if your content promotes yourself, a third party, or both.";
    const postingCap =
      "TikTok isn't accepting more posts from this account right now. Try again later.";
    let atPostingCap = false;
    const settings: Setting[] = video.settings.map((setting: Setting) =>
      setting.key === "stitch" ? { ...setting, unavailable_reason: stitchOff } : setting,
    );
    const settingGroups = ["content", "distribution", "disclosure", "media_accessibility"]
      .map((key) => ({
        key,
        label: key,
        settings: settings.filter((setting) => setting.group === key),
      }))
      .filter((group) => group.settings.length > 0);
    expect(settingGroups.flatMap((group) => group.settings)).toHaveLength(settings.length);
    let asked: Record<string, unknown> = {};
    await page.route("**/api/v1/capabilities/resolve", (route) => {
      const chosen = route.request().postDataJSON().account_settings?.[tiktok] ?? {};
      asked = chosen;
      const issue = (code: string, field: string, message: string) => ({
        severity: "error",
        code,
        field,
        provider: "tiktok",
        message,
        fallback_message: message,
      });
      const required = (key: string, label: string) =>
        chosen[key] ? [] : [issue("setting_required", key, `${label} is required`)];
      const issues = [
        ...required("content_posting_method", "Posting method"),
        ...required("privacy_level", "Who can view this post"),
        ...(chosen.commercial_content === true &&
        chosen.brand_organic_toggle !== true &&
        chosen.brand_content_toggle !== true
          ? [issue("setting_requires_any_of", "commercial_content", choiceRequired)]
          : []),
      ];
      return route.fulfill({
        json: {
          accounts: [
            {
              ...video,
              account_id: tiktok,
              settings,
              setting_groups: settingGroups,
              posting_as: "Studio Official",
              dynamic_options: {
                tiktok_privacy_levels: [
                  { value: "PUBLIC_TO_EVERYONE", label: "Everyone" },
                  { value: "SELF_ONLY", label: "Only me" },
                ],
              },
              segment_strategy: "native",
              available_formats: [],
              format_selection_required: false,
              // The server gives TikTok's refusal as the capability's reason, without an issue.
              ...(atPostingCap ? { unavailable_reason: postingCap } : {}),
              compatible: issues.length === 0 && !atPostingCap,
              issues,
              active_constraints: {},
              immediate_readiness: { state: "healthy", publishable: true },
              scheduled_readiness: { state: "healthy", publishable: true },
            },
          ],
        },
      });
    });
    await page.setViewportSize({ width: 1280, height: 900 });
    await authenticatePage(page, auth.token, { interfaceMode: "simple" });
    await page.goto("/");

    const chip = page.locator(`#simple-composer-account-${tiktok}`);
    if ((await chip.getAttribute("aria-pressed")) !== "true") await chip.click();
    // The posting method is TikTok's default, known from the first answer. The page asks again
    // with it by itself, so nobody is told to choose what is already chosen.
    await expect.poll(() => asked.content_posting_method).toBe("DIRECT_POST");
    await page.getByRole("textbox", { name: "Post text", exact: true }).fill("Launch day.");
    await page.waitForURL(/\/publications\/[0-9a-f-]{36}/);
    const path = `/api/v1/publications/${new URL(page.url()).pathname.split("/").pop()}`;
    const saved = async () =>
      (await (await request.get(path, { headers })).json()).renditions.find(
        (rendition: { social_account_id: string }) => rendition.social_account_id === tiktok,
      )?.settings ?? {};

    // The creator's nickname, and an audience nobody chose for them.
    const platform = page.getByTestId(`simple-composer-platform-${tiktok}`);
    await expect(platform).toContainText("Posting to Studio Official");
    const audience = page.locator(`#required-${tiktok}-privacy_level`);
    await expect(audience).toHaveText("Choose Who can view this post");

    // Interactions start off; the one this creator disabled in TikTok is greyed out with the reason.
    const comments = platform.getByRole("checkbox", { name: "Allow comments", exact: true });
    const stitch = platform.getByRole("checkbox", { name: "Allow Stitch", exact: true });
    await expect(comments).not.toBeChecked();
    await expect(
      platform.getByRole("checkbox", { name: "Allow Duet", exact: true }),
    ).not.toBeChecked();
    await expect(stitch).not.toBeChecked();
    await expect(stitch).toBeDisabled();
    await expect(stitch).toHaveAccessibleDescription(stitchOff);
    await expect(platform.getByText(stitchOff, { exact: true })).toBeVisible();
    await comments.check();
    await expect.poll(async () => (await saved()).comment).toBe(true);

    // The declaration sits with the publish button, above it, and links TikTok's page.
    const actions = page.getByTestId("simple-composer-actions");
    const declaration = actions.getByTestId("simple-composer-notices");
    const primary = actions.getByTestId("simple-composer-primary");
    await expect(declaration).toHaveText(
      "By posting, you agree to TikTok's Music Usage Confirmation.",
    );
    await expect(
      declaration.getByRole("link", { name: "Music Usage Confirmation", exact: true }),
    ).toHaveAttribute(
      "href",
      "https://www.tiktok.com/legal/page/global/music-usage-confirmation/en",
    );
    const declarationBox = (await declaration.boundingBox())!;
    const primaryBox = (await primary.boundingBox())!;
    expect(declarationBox.y + declarationBox.height).toBeLessThanOrEqual(primaryBox.y);

    await expect(primary).toBeDisabled();
    await audience.click();
    await page.getByRole("option", { name: "Everyone", exact: true }).click();
    await expect(primary).toBeEnabled();

    // Disclosure starts off. Turned on, it needs a choice before the post can go out.
    const disclosure = platform.getByRole("checkbox", {
      name: "Disclose commercial content",
      exact: true,
    });
    const yourBrand = platform.getByRole("checkbox", { name: "Your brand", exact: true });
    const branded = platform.getByRole("checkbox", { name: "Branded content", exact: true });
    await expect(disclosure).not.toBeChecked();
    await expect(yourBrand).toHaveCount(0);
    await disclosure.check();
    await expect(yourBrand).not.toBeChecked();
    await expect(branded).not.toBeChecked();
    await expect(platform.getByText(choiceRequired, { exact: true })).toBeVisible();
    await expect(primary).toBeDisabled();
    // The button is disabled with the reason on hover and, for touch, written beside it.
    await expect(primary).toHaveAttribute("title", `TikTok: ${choiceRequired}`);
    await expect(page.getByTestId("simple-composer-blocked")).toHaveText(
      `TikTok: ${choiceRequired}`,
    );

    await yourBrand.check();
    await expect(platform).toContainText('Your video will be labeled as "Promotional content".');
    await expect(primary).toBeEnabled();
    await expect(declaration).toHaveText(
      "By posting, you agree to TikTok's Music Usage Confirmation.",
    );

    // Branded content changes the label and the declaration, and cannot be private.
    await branded.check();
    await expect(platform).toContainText('Your video will be labeled as "Paid partnership".');
    await expect(platform).not.toContainText("Promotional content");
    await expect(declaration).toHaveText(
      "By posting, you agree to TikTok's Branded Content Policy and Music Usage Confirmation.",
    );
    await expect(
      declaration.getByRole("link", { name: "Branded Content Policy", exact: true }),
    ).toHaveAttribute("href", "https://www.tiktok.com/legal/page/global/bc-policy/en");
    await expect(declaration.getByRole("link")).toHaveCount(2);
    await audience.click();
    const onlyMe = page.getByRole("option", { name: /Only me/ });
    await expect(onlyMe).toBeDisabled();
    await expect(onlyMe).toContainText("Branded content visibility cannot be set to private.");
    await page.keyboard.press("Escape");
    await expect
      .poll(async () => {
        const stored = await saved();
        return [
          stored.commercial_content,
          stored.brand_organic_toggle,
          stored.brand_content_toggle,
        ];
      })
      .toEqual([true, true, true]);

    // Turning disclosure off clears both choices.
    await disclosure.uncheck();
    await expect(yourBrand).toHaveCount(0);
    await expect
      .poll(async () => {
        const stored = await saved();
        return [
          stored.commercial_content,
          stored.brand_organic_toggle,
          stored.brand_content_toggle,
        ];
      })
      .toEqual([false, false, false]);

    // When TikTok stops taking posts from this creator, the page stops too and says to try later.
    await expect(primary).toBeEnabled();
    atPostingCap = true;
    await comments.uncheck();
    // It is said on TikTok's own block, where the author is looking.
    await expect(platform).toContainText(postingCap);
    await expect(primary).toBeDisabled();
    await expect(page.getByTestId("simple-composer-blocked")).toHaveText(postingCap);

    // On a phone the declaration stays in view with the publish button.
    await page.setViewportSize({ width: 390, height: 800 });
    await expect(declaration).toBeInViewport({ ratio: 1 });
    await expect(primary).toBeInViewport({ ratio: 1 });
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(
      390,
    );
  });

  test("a new post starts from what the account chose on its last sent post", async ({
    page,
    request,
  }) => {
    test.setTimeout(60_000);
    const auth = await registerUser(request, `simple-last-${randomUUID()}@example.com`);
    const workspace = await createWorkspace(request, auth.token, "Simple last choices");
    const youtube = randomUUID();
    const sent = randomUUID();
    execute(
      `INSERT INTO social_accounts (id,workspace_id,slug,platform,account_id,account_username,access_token_encrypted,is_active) VALUES ('${youtube}','${workspace.id}','simple-${youtube}','youtube','${youtube}','studio','\\x00',true);`,
    );
    // A post that already went out: private, not made for kids, with its own title.
    execute(
      `INSERT INTO publications (id,workspace_id,created_by,title,source_content,status) SELECT '${sent}',w.id,o.created_by,'Earlier video','Earlier video','published' FROM workspaces w JOIN organizations o ON o.id = w.organization_id WHERE w.id = '${workspace.id}';`,
    );
    execute(
      `INSERT INTO renditions (id,publication_id,social_account_id,target_key,platform,profile,settings_json,status) VALUES ('${randomUUID()}','${sent}','${youtube}','${youtube}','youtube','video_post','{"privacy":"private","self_declared_made_for_kids":false,"title":"Earlier video"}','published');`,
    );
    const setting = (key: string, extra: Partial<Setting>): Setting => ({
      key,
      type: "text",
      scope: "destination",
      control: "text",
      group: "content",
      label: key,
      message_key: "",
      required: false,
      ...extra,
    });
    const title = setting("title", { label: "Title", required: true });
    const privacy = setting("privacy", {
      type: "select",
      control: "select",
      label: "Privacy",
      required: true,
      options: ["public", "private"],
    });
    const madeForKids = setting("self_declared_made_for_kids", {
      type: "boolean",
      control: "optional_boolean",
      group: "disclosure",
      label: "Made for kids",
    });
    await page.route("**/api/v1/capabilities/resolve", (route) => {
      const chosen = route.request().postDataJSON().account_settings?.[youtube]?.privacy;
      return route.fulfill({
        json: {
          accounts: [
            {
              account_id: youtube,
              provider: "youtube",
              profile: "video_post",
              output_profile: "youtube.video",
              segment_strategy: "native",
              compatible: true,
              text_limit: 5000,
              media: { min_count: 0, max_count: 1, allowed_mimes: [] },
              settings: [title, privacy, madeForKids],
              setting_groups: [
                { key: "content", label: "Content", settings: [title, privacy] },
                { key: "disclosure", label: "Disclosure", settings: [madeForKids] },
              ],
              issues: chosen
                ? []
                : [
                    {
                      severity: "error",
                      code: "setting_required",
                      field: "privacy",
                      provider: "youtube",
                      message: "Choose who can see the video",
                      fallback_message: "Choose who can see the video",
                    },
                  ],
              active_constraints: {},
              immediate_readiness: { state: "healthy", publishable: true },
              scheduled_readiness: { state: "healthy", publishable: true },
            },
          ],
        },
      });
    });
    await page.setViewportSize({ width: 1280, height: 900 });
    await authenticatePage(page, auth.token, { interfaceMode: "simple" });
    await page.goto("/");
    await expect(page.getByTestId("simple-composer")).toBeVisible();
    const chip = page.locator(`#simple-composer-account-${youtube}`);
    if ((await chip.getAttribute("aria-pressed")) !== "true") await chip.click();

    // Who can see it and the audience answer come back; nobody has to pick them again.
    const select = page.locator(`#required-${youtube}-privacy`);
    const kids = page.locator(`#simple-setting-${youtube}-self_declared_made_for_kids`);
    await expect(select).toHaveText(/private/i);
    await expect(kids).toHaveText("No");
    await expect(page.locator(`#required-${youtube}-privacy-fault`)).toHaveCount(0);
    // What was written for the earlier video stays with that video.
    await expect(page.locator("#simple-composer-title")).toHaveValue("");

    await page.locator("#simple-composer-title").fill("New video");
    await page.getByRole("textbox", { name: "Video description", exact: true }).fill("Out now.");
    await page.waitForURL(/\/publications\/[0-9a-f-]{36}/);
    const path = `/api/v1/publications/${new URL(page.url()).pathname.split("/").pop()}`;
    const saved = async () =>
      (
        await (
          await request.get(path, { headers: { Authorization: `Bearer ${auth.token}` } })
        ).json()
      ).renditions.find(
        (rendition: { social_account_id: string }) => rendition.social_account_id === youtube,
      )?.settings;
    await expect.poll(async () => (await saved())?.privacy).toBe("private");
    expect((await saved()).self_declared_made_for_kids).toBe(false);
    expect((await saved()).title).toBe("New video");

    // The author's own choice replaces it and is not overwritten again.
    await select.click();
    await page.getByRole("option", { name: /public/i }).click();
    await expect.poll(async () => (await saved())?.privacy).toBe("public");
    await page.reload();
    await expect(page.locator(`#required-${youtube}-privacy`)).toHaveText(/public/i);
  });

  test("schedules a post by posting plan, each account at its own next free time", async ({
    page,
    request,
  }) => {
    test.setTimeout(60_000);
    const auth = await registerUser(request, `simple-plan-${randomUUID()}@example.com`);
    const workspace = await createWorkspace(request, auth.token, "Simple plans");
    const shared = randomUUID();
    const own = randomUUID();
    for (const id of [shared, own])
      execute(
        `INSERT INTO social_accounts (id,workspace_id,slug,platform,account_id,account_username,access_token_encrypted,is_active) VALUES ('${id}','${workspace.id}','plan-${id}','bluesky','${id}','studio-${id.slice(0, 6)}','\\x00',true);`,
      );
    const headers = { Authorization: `Bearer ${auth.token}` };
    const everyDay = [0, 1, 2, 3, 4, 5, 6];
    const created = await request.post("/api/v1/posting-plans", {
      headers,
      data: {
        workspace_id: workspace.id,
        name: "Daily shorts",
        times: [
          { days: everyDay, hour: 9, minute: 0 },
          { days: everyDay, hour: 21, minute: 0, account_id: own },
        ],
      },
    });
    expect(created.ok()).toBe(true);
    const plan = await created.json();
    await page.route("**/api/v1/capabilities/resolve", (route) =>
      route.fulfill({
        json: {
          accounts: [shared, own].map((account_id) => ({
            account_id,
            provider: "bluesky",
            profile: "short_text",
            output_profile: "bluesky.post",
            segment_strategy: "native",
            compatible: true,
            text_limit: 300,
            media: { min_count: 0, max_count: 4, allowed_mimes: [] },
            settings: [],
            setting_groups: [],
            issues: [],
            active_constraints: {},
            immediate_readiness: { state: "healthy", publishable: true },
            scheduled_readiness: { state: "healthy", publishable: true },
          })),
        },
      }),
    );
    // The fake accounts cannot pass the server's authorization check; the times are saved before it.
    await page.route("**/api/v1/publications/*/validate", (route) =>
      route.fulfill({ json: { valid: true, issues: [] } }),
    );
    let scheduled = false;
    await page.route("**/api/v1/publications/*/schedule", (route) => {
      scheduled = true;
      return route.fulfill({ json: { message: "Scheduled!", publication_id: "", renditions: [] } });
    });
    await page.setViewportSize({ width: 1280, height: 900 });
    await authenticatePage(page, auth.token, { interfaceMode: "simple" });
    await page.goto("/");
    await expect(page.getByTestId("simple-composer")).toBeVisible();
    for (const id of [shared, own]) {
      const chip = page.locator(`#simple-composer-account-${id}`);
      if ((await chip.getAttribute("aria-pressed")) !== "true") await chip.click();
    }
    await page.getByRole("textbox", { name: "Post text", exact: true }).fill("Daily clip.");
    await page.waitForURL(/\/publications\/[0-9a-f-]{36}/);
    const path = `/api/v1/publications/${new URL(page.url()).pathname.split("/").pop()}`;

    await page.getByRole("radio", { name: /By posting plan/ }).click();
    const choice = page.getByTestId("simple-composer-plan");
    await choice.getByRole("button", { name: "Plan", exact: true }).click();
    await page.getByRole("option", { name: "Daily shorts", exact: true }).click();
    // The plan gives the two accounts different times, so each one is listed.
    await expect(choice.getByRole("listitem")).toHaveCount(2);
    const primary = page.getByTestId("simple-composer-primary");
    await expect(primary).toHaveText("Schedule by plan");

    const placed = await request.post(`/api/v1/posting-plans/${plan.id}/placement`, {
      headers,
      data: { workspace_id: workspace.id, account_ids: [shared, own] },
    });
    const destinations: { account_id: string; at: string }[] = (await placed.json()).placements[0]
      .destinations;
    const expected = Object.fromEntries(
      destinations.map(({ account_id, at }) => [account_id, new Date(at).getTime()]),
    );
    expect(expected[shared]).not.toBe(expected[own]);

    await primary.click();
    await expect.poll(() => scheduled).toBe(true);
    const post = await (await request.get(path, { headers })).json();
    expect(post.renditions).toHaveLength(2);
    for (const rendition of post.renditions as {
      social_account_id: string;
      schedule_override?: string;
    }[]) {
      const at = new Date(rendition.schedule_override ?? post.scheduled_at).getTime();
      expect(at, rendition.social_account_id).toBe(expected[rendition.social_account_id]);
    }
  });

  test("suggests times with the target market's clock and keeps a first comment", async ({
    page,
    request,
  }) => {
    test.setTimeout(60_000);
    const auth = await registerUser(request, `simple-times-${randomUUID()}@example.com`);
    const workspace = await createWorkspace(request, auth.token, "Simple times");
    const headers = { Authorization: `Bearer ${auth.token}` };
    const instagram = randomUUID();
    execute(
      `INSERT INTO social_accounts (id,workspace_id,slug,platform,account_id,account_username,access_token_encrypted,is_active) VALUES ('${instagram}','${workspace.id}','times-${instagram}','instagram','${instagram}','studio','\\x00',true);`,
    );
    const zones = await request.patch(`/api/v1/workspaces/${workspace.id}/settings`, {
      headers,
      data: { timezone: "Asia/Shanghai", target_timezone: "America/Los_Angeles" },
    });
    expect(zones.ok()).toBe(true);
    const firstComment: Setting = {
      key: "first_comment",
      type: "textarea",
      scope: "segment",
      control: "follow_up",
      group: "content",
      label: "First comment",
      message_key: "",
      required: false,
    };
    await page.route("**/api/v1/capabilities/resolve", (route) =>
      route.fulfill({
        json: {
          accounts: [
            {
              account_id: instagram,
              provider: "instagram",
              profile: "feed_post",
              output_profile: "instagram.feed",
              segment_strategy: "native",
              compatible: true,
              text_limit: 2200,
              media: { min_count: 0, max_count: 10, allowed_mimes: [] },
              settings: [firstComment],
              setting_groups: [{ key: "content", label: "Content", settings: [firstComment] }],
              issues: [],
              active_constraints: {},
              immediate_readiness: { state: "healthy", publishable: true },
              scheduled_readiness: { state: "healthy", publishable: true },
            },
          ],
        },
      }),
    );
    await page.setViewportSize({ width: 1280, height: 900 });
    await authenticatePage(page, auth.token, { interfaceMode: "simple" });
    await page.goto("/");
    await expect(page.getByTestId("simple-composer")).toBeVisible();
    const chip = page.locator(`#simple-composer-account-${instagram}`);
    if ((await chip.getAttribute("aria-pressed")) !== "true") await chip.click();
    await page.getByRole("textbox", { name: "Post text", exact: true }).fill("New level out.");
    await page.waitForURL(/\/publications\/[0-9a-f-]{36}/);
    const path = `/api/v1/publications/${new URL(page.url()).pathname.split("/").pop()}`;

    // The first comment is folded away until it is wanted, then saved as the follow-up segment.
    await page.getByRole("button", { name: "Add a first comment", exact: true }).click();
    const comment = page.getByRole("textbox", { name: "First comment", exact: true });
    await expect(comment).toBeFocused();
    await comment.fill("Play it: https://example.com/game");
    await expect
      .poll(async () => {
        const post = await (await request.get(path, { headers })).json();
        return post.renditions[0]?.segments?.map((segment: { body: string }) => segment.body);
      })
      .toContain("Play it: https://example.com/game");

    // A new account has no results yet, so the three times are the usual hours, each also
    // read in the target market. One press picks a time.
    await page.getByRole("radio", { name: /Schedule for later/ }).click();
    const times = page
      .getByTestId("simple-composer-recommended")
      .getByRole("button", { name: /Usual/ });
    await expect(times).toHaveCount(3);
    for (const time of await times.all()) await expect(time).toContainText("Pacific Time:");
    await times.first().click();
    await expect(times.first()).toHaveAttribute("aria-pressed", "true");
    await expect(page.getByTestId("simple-composer-primary")).toHaveText(/Schedule for \S/);
  });

  test("a scheduled post says that a new time or text is stored, and is called a post", async ({
    page,
    request,
  }) => {
    const auth = await registerUser(request, `simple-reschedule-${randomUUID()}@example.com`);
    const workspace = await createWorkspace(request, auth.token, "Simple changes");
    const account = randomUUID();
    execute(
      `INSERT INTO social_accounts (id,workspace_id,slug,platform,account_id,account_username,access_token_encrypted,is_active) VALUES ('${account}','${workspace.id}','change-${account}','bluesky','${account}','studio','\\x00',true);`,
    );
    const headers = { Authorization: `Bearer ${auth.token}` };
    const post = await createPublication(request, auth.token, workspace.id, "We open tomorrow.", {
      social_account_ids: [account],
    });
    execute(
      `UPDATE publications SET status='scheduled', scheduled_at=now() + interval '2 days' WHERE id='${post.id}'; UPDATE renditions SET status='scheduled' WHERE publication_id='${post.id}';`,
    );
    await answerForBluesky(page, account);
    // The fake account cannot pass the server's authorization check; the change is saved before it.
    await page.route("**/api/v1/publications/*/validate", (route) =>
      route.fulfill({ json: { valid: true, issues: [] } }),
    );
    let refuse = false;
    await page.route("**/api/v1/publications/*/schedule", (route) =>
      refuse
        ? route.fulfill({
            status: 503,
            contentType: "application/problem+json",
            json: { title: "Unavailable", status: 503, detail: "try again" },
          })
        : route.fulfill({
            json: { message: "Scheduled!", publication_id: post.id, renditions: [] },
          }),
    );
    await page.setViewportSize({ width: 390, height: 844 });
    await authenticatePage(page, auth.token, { interfaceMode: "simple" });
    const confetti = await countConfetti(page);
    await page.goto(`/publications/${post.id}?workspace_id=${workspace.id}`);
    const save = page.getByTestId("composer-save-changes");
    const stored = page.getByTestId("composer-changes-saved");
    // Stored as it stands, there is nothing to save; the tab names what is open.
    await expect(save).toBeDisabled();
    await expect(page).toHaveTitle(/^Edit post - /);

    const at = async () =>
      (await (await request.get(`/api/v1/publications/${post.id}`, { headers })).json())
        .scheduled_at;
    const before = await at();
    await page.getByTestId("composer-edit-schedule").click();
    const dialog = page.getByTestId("schedule-dialog-shell");
    await dialog.getByRole("button", { name: "In 3 hours", exact: true }).click();
    await dialog.getByRole("button", { name: "Reschedule", exact: true }).click();
    await expect(stored).toHaveText("Edits saved");
    await expect(save).toHaveCount(0);
    expect(await at()).not.toBe(before);
    // The page stays open and nothing covers the buttons at its foot.
    await expect(page).toHaveURL(new RegExp(`/publications/${post.id}`));
    await expect(page.locator("[data-sonner-toast]")).toHaveCount(0);

    // The button comes back with the next change. It stays for another try while the time could
    // not be confirmed, and leaves again once everything is stored.
    await page.getByRole("textbox", { name: "Post text", exact: true }).fill("We open on Monday.");
    await expect(stored).toHaveCount(0);
    refuse = true;
    await save.click();
    await expect(page.getByTestId("simple-composer-sheet").getByRole("alert")).toBeVisible();
    await expect(stored).toHaveCount(0);
    refuse = false;
    await save.click();
    await expect(stored).toBeVisible();
    // It goes out another day, so there is nothing to celebrate yet.
    expect(await confetti()).toBe(0);

    // Deleting it asks about a post, not about a draft.
    await page.getByTestId("composer-edit-menu").click();
    await page.getByTestId("composer-delete").click();
    await expect(page.getByRole("dialog", { name: "Delete this post?" })).toBeVisible();
  });

  test("Publish now stays as it is while the draft is stored, and waits for that save", async ({
    page,
    request,
  }) => {
    const auth = await registerUser(request, `simple-steady-${randomUUID()}@example.com`);
    const workspace = await createWorkspace(request, auth.token, "Simple steady");
    const account = randomUUID();
    execute(
      `INSERT INTO social_accounts (id,workspace_id,slug,platform,account_id,account_username,access_token_encrypted,is_active) VALUES ('${account}','${workspace.id}','steady-${account}','bluesky','${account}','studio','\\x00',true);`,
    );
    await answerForBluesky(page, account);
    const calls: string[] = [];
    let release = () => {};
    const held = new Promise<void>((resolve) => (release = resolve));
    await page.route("**/api/v1/publications", async (route) => {
      if (route.request().method() !== "POST") return route.fallback();
      calls.push("create");
      await held;
      await route.continue();
    });
    await page.route("**/api/v1/publications/*/validate", (route) =>
      route.fulfill({ json: { valid: true, issues: [] } }),
    );
    await page.route("**/api/v1/publications/*/publish-now", (route) => {
      calls.push("publish");
      const id = route.request().url().split("/").at(-2);
      return route.fulfill({
        json: {
          publication_id: id,
          status: "scheduled",
          revision: 2,
          renditions: [
            {
              id: execute(`SELECT id FROM renditions WHERE publication_id='${id}';`).trim(),
              platform: "bluesky",
              social_account_id: account,
              status: "scheduled",
              target_key: "bluesky",
            },
          ],
        },
      });
    });
    await authenticatePage(page, auth.token, { interfaceMode: "simple" });
    await page.goto("/");
    const chip = page.locator(`#simple-composer-account-${account}`);
    if ((await chip.getAttribute("aria-pressed")) !== "true") await chip.click();
    await page.getByRole("textbox", { name: "Post text", exact: true }).fill("Tram 28.");

    // The page stores the draft by itself. That takes a moment, and nothing at the foot changes.
    await expect.poll(() => calls).toEqual(["create"]);
    const publish = page.getByTestId("simple-composer-primary");
    await expect(page.getByTestId("simple-composer-status")).toHaveText("Ready to post.");
    await expect(publish).toBeEnabled();
    await expect(publish).toHaveText("Publish now");

    // Pressed right then, the post waits for that save and goes out once.
    await publish.click();
    await expect(publish).toBeDisabled();
    release();
    await expect(page.getByTestId("composer-delivery-feedback")).toContainText("Sending now.");
    expect(calls).toEqual(["create", "publish"]);
  });

  test("confetti waits until every account has the post, and one failure means none", async ({
    page,
    request,
  }) => {
    test.setTimeout(60_000);
    const auth = await registerUser(request, `simple-confetti-${randomUUID()}@example.com`);
    const workspace = await createWorkspace(request, auth.token, "Simple confetti");
    const accounts = [randomUUID(), randomUUID(), randomUUID()];
    for (const id of accounts)
      execute(
        `INSERT INTO social_accounts (id,workspace_id,slug,platform,account_id,account_username,access_token_encrypted,is_active) VALUES ('${id}','${workspace.id}','confetti-${id}','bluesky','${id}','studio-${id.slice(0, 6)}','\\x00',true);`,
      );
    await answerForBluesky(page, ...accounts);
    // The fake accounts cannot pass the server's authorization check.
    await page.route("**/api/v1/publications/*/validate", (route) =>
      route.fulfill({ json: { valid: true, issues: [] } }),
    );
    let sent = "";
    const accept = (route: Route) => {
      sent = route.request().url().split("/").at(-2) ?? "";
      const renditions = JSON.parse(
        execute(
          `UPDATE renditions SET status='publishing' WHERE publication_id='${sent}'; SELECT json_agg(json_build_object('id',id,'platform',platform,'social_account_id',social_account_id,'status','scheduled','target_key',target_key)) FROM renditions WHERE publication_id='${sent}';`,
        ),
      );
      return route.fulfill({
        json: { publication_id: sent, status: "scheduled", revision: 2, renditions },
      });
    };
    await page.route("**/api/v1/publications/*/publish-now", accept);
    await page.route("**/api/v1/publications/*/schedule", accept);
    const result = (account: string, status: "published" | "failed") =>
      execute(
        `UPDATE renditions SET status='${status}' WHERE publication_id='${sent}' AND social_account_id='${account}';`,
      );
    await authenticatePage(page, auth.token, { interfaceMode: "simple" });
    const confetti = await countConfetti(page);
    await page.goto("/");
    const results = page.getByTestId("composer-delivery-feedback");
    const primary = page.getByTestId("simple-composer-primary");
    const write = async (text: string) => {
      for (const id of accounts) {
        const chip = page.locator(`#simple-composer-account-${id}`);
        if ((await chip.getAttribute("aria-pressed")) !== "true") await chip.click();
      }
      await page.getByRole("textbox", { name: "Post text", exact: true }).fill(text);
    };
    const another = results.getByRole("button", { name: "Create another", exact: true });

    await write("Nobody takes this one.");
    await primary.click();
    await expect(results).toContainText("Sending now.");
    for (const id of accounts) result(id, "failed");
    await expect(results).toContainText(
      /Not published: @studio-\w+ \(Bluesky\), .+ next step are below\./,
    );
    expect(await confetti()).toBe(0);

    await another.click();
    await write("Two of three take this one.");
    await primary.click();
    await expect(results).toContainText("Sending now.");
    result(accounts[0], "failed");
    await expect(results).toContainText("1 failed");
    expect(await confetti()).toBe(0);
    for (const id of accounts.slice(1)) result(id, "published");
    await expect(results).toContainText(
      `Not published: @studio-${accounts[0].slice(0, 6)} (Bluesky).`,
    );
    expect(await confetti()).toBe(0);

    await another.click();
    await write("Everybody takes this one.");
    await primary.click();
    // It goes out now, so nothing calls it scheduled.
    await expect(results.getByRole("article").first()).toContainText("Publishing");
    result(accounts[0], "published");
    await expect(results).toContainText("1 succeeded");
    expect(await confetti()).toBe(0);
    for (const id of accounts.slice(1)) result(id, "published");
    await expect(results).toContainText("Everything is out.");
    await expect.poll(confetti).toBe(1);
    // The platform's address of the post can be stored a moment later.
    execute(
      `UPDATE renditions SET external_url='https://bsky.app/profile/studio/post/1' WHERE publication_id='${sent}' AND social_account_id='${accounts[0]}';`,
    );
    await expect(results.getByRole("link", { name: "View on Bluesky" })).toBeVisible();
    expect(await confetti()).toBe(1);

    // A post that is planned for later is not out yet.
    await another.click();
    await write("This one can wait.");
    await page.getByRole("radio", { name: /Schedule for later/ }).click();
    await primary.click();
    const dialog = page.getByTestId("schedule-dialog-shell");
    await dialog.getByRole("button", { name: "In 3 hours", exact: true }).click();
    await dialog.getByRole("button", { name: "Schedule", exact: true }).click();
    await expect(results).toContainText("Scheduled for");
    expect(await confetti()).toBe(1);
  });

  test("shows each account's result in place of the form once a post is sent", async ({
    page,
    request,
  }) => {
    const auth = await registerUser(request, `simple-sent-${randomUUID()}@example.com`);
    const workspace = await createWorkspace(request, auth.token, "Simple sent");
    const discord = randomUUID();
    execute(
      `INSERT INTO social_accounts (id,workspace_id,slug,platform,account_id,account_username,access_token_encrypted,is_active) VALUES ('${discord}','${workspace.id}','sent-${discord}','discord','${discord}','launches','\\x00',true);`,
    );
    await page.route("**/api/v1/capabilities/resolve", (route) =>
      route.fulfill({
        json: {
          accounts: [
            {
              account_id: discord,
              provider: "discord",
              profile: "short_text",
              output_profile: "discord.message",
              segment_strategy: "native",
              compatible: true,
              text_limit: 2000,
              media: { min_count: 0, max_count: 10, allowed_mimes: [] },
              settings: [],
              setting_groups: [],
              issues: [],
              active_constraints: {},
              immediate_readiness: { state: "healthy", publishable: true },
              scheduled_readiness: { state: "healthy", publishable: true },
            },
          ],
        },
      }),
    );
    // The platform is not called: the request is accepted, and the result is
    // written to the database afterwards, as the worker would.
    let sent = "";
    await page.route("**/api/v1/publications/*/publish-now", (route) => {
      sent = route.request().url().split("/").at(-2) ?? "";
      execute(`UPDATE renditions SET status='publishing' WHERE publication_id='${sent}';`);
      return route.fulfill({
        json: {
          publication_id: sent,
          status: "scheduled",
          revision: 2,
          renditions: [
            {
              id: execute(`SELECT id FROM renditions WHERE publication_id='${sent}';`).trim(),
              platform: "discord",
              social_account_id: discord,
              status: "scheduled",
              target_key: "discord",
            },
          ],
        },
      });
    });
    await authenticatePage(page, auth.token, { interfaceMode: "simple" });
    await page.goto("/");
    const chip = page.locator(`#simple-composer-account-${discord}`);
    if ((await chip.getAttribute("aria-pressed")) !== "true") await chip.click();
    await page.getByRole("textbox", { name: "Post text", exact: true }).fill("Out now.");
    await page.waitForURL(/\/publications\/[0-9a-f-]{36}/);
    const primary = page.getByTestId("simple-composer-primary");
    await expect(primary).toHaveText("Publish now");
    await primary.click();

    // The results take the form's place, and the reader is taken to them.
    const results = page.getByTestId("composer-delivery-feedback");
    await expect(results.getByRole("heading", { name: "Results by account" })).toBeFocused();
    await expect(results).toContainText("Sending now.");
    await expect(page.getByTestId("simple-composer-sheet")).toBeHidden();
    await expect(primary).toBeHidden();

    // The result arrives by itself, with the way to the post on the platform.
    const link = "https://discord.com/channels/11/22/33";
    execute(
      `UPDATE renditions SET status='published', external_id='33', external_url='${link}' WHERE publication_id='${sent}'; UPDATE publications SET status='published' WHERE id='${sent}';`,
    );
    await expect(results).toContainText("Everything is out.");
    await expect(results.locator(`a[href="${link}"]`)).toBeVisible();

    // The next post starts from an empty form.
    await results.getByRole("button", { name: "Create another", exact: true }).click();
    await expect(page.getByTestId("simple-composer-sheet")).toBeVisible();
    await expect(page.getByRole("textbox", { name: "Post text", exact: true })).toHaveText("");
  });
});

test.describe("choosing a time in Chinese", () => {
  // The workspace keeps UTC. In the hours when another zone already has tomorrow, the
  // calendar's "today" would be a day whose midnight is still ahead.
  test.use({
    serviceWorkers: "block",
    locale: "zh-CN",
    timezoneId: "UTC",
    viewport: { width: 390, height: 844 },
  });

  test("starts from the next free slot, which leaves with the window", async ({
    page,
    request,
  }) => {
    const auth = await registerUser(request, `slot-${randomUUID()}@example.com`);
    const workspace = await createWorkspace(request, auth.token, "Slots");
    const account = randomUUID();
    execute(
      `INSERT INTO social_accounts (id,workspace_id,slug,platform,account_id,account_username,access_token_encrypted,is_active) VALUES ('${account}','${workspace.id}','slot-${account}','bluesky','${account}','studio','\\x00',true);`,
    );
    await answerForBluesky(page, account);
    await authenticatePage(page, auth.token, { interfaceMode: "simple" });
    await page.goto("/");
    const chip = page.locator(`#simple-composer-account-${account}`);
    if ((await chip.getAttribute("aria-pressed")) !== "true") await chip.click();
    await page.locator("#post-textarea-0").fill("改天再发");
    await page.getByRole("radio").nth(1).click();
    const primary = page.getByTestId("simple-composer-primary");
    await expect(primary).toBeEnabled();
    const before = await primary.textContent();
    await primary.click();
    const dialog = page.getByTestId("schedule-dialog-shell");
    const time = dialog.locator("#composer-schedule-time");
    await expect(time).toHaveValue(/^\d\d:\d\d$/);
    await expect(dialog).toContainText(/20\d\d年1?\d月/);
    await page.keyboard.press("Escape");
    await expect(dialog).toHaveCount(0);
    await expect(primary).toHaveText(before!);

    // A time that has passed stays as it was picked, with the reason beside it.
    await primary.click();
    await expect(time).toHaveValue(/^\d\d:\d\d$/);
    await dialog.locator("[data-bits-day][data-today]").click();
    await time.fill("00:00");
    await expect(dialog.getByRole("alert")).toHaveText("请选择未来日期和时间。");
    await expect(time).toHaveValue("00:00");
  });
});

test.describe("simple publish page on a phone", () => {
  test.use({
    serviceWorkers: "block",
    viewport: { width: 390, height: 844 },
    hasTouch: true,
    isMobile: true,
  });

  test("the keyboard leaves the text in view, and the buttons come back with nothing moved", async ({
    page,
    request,
  }) => {
    const auth = await registerUser(request, `simple-keyboard-${randomUUID()}@example.com`);
    const workspace = await createWorkspace(request, auth.token, "Simple keyboard");
    const account = randomUUID();
    execute(
      `INSERT INTO social_accounts (id,workspace_id,slug,platform,account_id,account_username,access_token_encrypted,is_active) VALUES ('${account}','${workspace.id}','keyboard-${account}','bluesky','${account}','studio','\\x00',true);`,
    );
    await answerForBluesky(page, account);
    await authenticatePage(page, auth.token, { interfaceMode: "simple" });
    // An iPhone's keyboard covers the page: the visible part shrinks, the page does not.
    await page.addInitScript(() => {
      const viewport = Object.assign(new EventTarget(), { width: 390, height: 844, offsetTop: 0 });
      Object.defineProperty(window, "visualViewport", { value: viewport });
      Object.assign(window, {
        showKeyboard(width: number, height: number) {
          Object.assign(viewport, { width, height });
          viewport.dispatchEvent(new Event("resize"));
        },
      });
    });
    const keyboard = (width: number, height: number) =>
      page.evaluate(
        ([w, h]) =>
          (window as unknown as { showKeyboard(w: number, h: number): void }).showKeyboard(w, h),
        [width, height],
      );
    await page.goto("/");
    const text = page.getByRole("textbox", { name: "Post text", exact: true });
    const actions = page.getByTestId("simple-composer-actions");
    const navigation = page.locator("[data-slot='mobile-bottom-nav']");
    await expect(actions).toBeVisible();
    const foot = async () => {
      const bar = (await actions.boundingBox())!;
      return Math.abs(bar.y + bar.height - (await navigation.boundingBox())!.y);
    };
    expect(await foot()).toBeLessThan(2);
    await page.evaluate(() => window.scrollTo(0, 60));
    expect(await foot()).toBeLessThan(2);

    await text.tap();
    await keyboard(390, 500);
    await expect(actions).toBeHidden();
    await expect(navigation).toBeHidden();
    const lines = () =>
      text.evaluate((field) => {
        const { top, bottom } = field.getBoundingClientRect();
        const line = parseFloat(getComputedStyle(field).lineHeight);
        return (Math.min(bottom, 500) - Math.max(top, 0)) / line;
      });
    expect(await lines()).toBeGreaterThanOrEqual(5);

    const writing = (await text.boundingBox())!.y;
    await text.blur();
    await keyboard(390, 844);
    await expect(actions).toBeVisible();
    expect(await foot()).toBeLessThan(2);
    expect(Math.abs((await text.boundingBox())!.y - writing)).toBeLessThan(2);

    // Its height does not depend on what it says.
    const height = (await actions.boundingBox())!.height;
    await text.fill("Ready to go");
    await expect(page.getByTestId("simple-composer-status")).toContainText("Ready to post.");
    expect((await actions.boundingBox())!.height).toBe(height);
  });

  test("a time taken away and given back while the draft is being saved is stored", async ({
    page,
    request,
  }) => {
    const auth = await registerUser(request, `simple-back-${randomUUID()}@example.com`);
    const workspace = await createWorkspace(request, auth.token, "One account");
    const account = randomUUID();
    execute(
      `INSERT INTO social_accounts (id,workspace_id,slug,platform,account_id,account_username,access_token_encrypted,is_active) VALUES ('${account}','${workspace.id}','back-${account}','bluesky','${account}','studio','\\x00',true);`,
    );
    await answerForBluesky(page, account);
    await authenticatePage(page, auth.token, { interfaceMode: "simple" });
    const at = new Date(Date.now() + 30 * 24 * 60 * 60 * 1000).toISOString();
    const post = await createPublication(request, auth.token, workspace.id, "Next month.", {
      social_account_ids: [account],
      scheduled_at: at,
    });
    const storedTime = async () => {
      const saved = await request.get(`/api/v1/publications/${post.id}`, {
        headers: { Authorization: `Bearer ${auth.token}` },
      });
      return ((await saved.json()) as { scheduled_at?: string }).scheduled_at ?? "";
    };

    // The first save takes longer than the two seconds after which the next one is due.
    let letGo = () => {};
    const held = new Promise<void>((resolve) => (letGo = resolve));
    const saves: string[] = [];
    await page.route(`**/api/v1/publications/${post.id}`, async (route) => {
      if (route.request().method() !== "GET" && saves.push(route.request().method()) === 1)
        await held;
      await route.continue();
    });
    await page.goto(`/publications/${post.id}`);
    const modes = page.getByRole("radio");
    await expect(modes.nth(1)).toBeChecked({ timeout: 20_000 });
    await modes.nth(0).tap();
    await expect.poll(() => saves.length).toBe(1);
    await modes.nth(1).tap();
    await page.waitForTimeout(3_000);
    letGo();
    // Without the second save the page shows a time that the server does not have.
    await expect.poll(() => saves.length).toBe(2);
    await expect.poll(storedTime).not.toBe("");
  });

  test("the publish button shows its whole label in every language", async ({ page, request }) => {
    // Fourteen languages, each on seven screens.
    test.setTimeout(480_000);
    const auth = await registerUser(request, `simple-label-${randomUUID()}@example.com`);
    const empty = await createWorkspace(request, auth.token, "No account");
    const workspace = await createWorkspace(request, auth.token, "One account");
    // Another zone than this device's stands beside the time, and this one has the longest name.
    const zone = await request.patch(`/api/v1/workspaces/${workspace.id}/settings`, {
      headers: { Authorization: `Bearer ${auth.token}` },
      data: { timezone: "Asia/Kolkata" },
    });
    expect(zone.ok()).toBe(true);
    const account = randomUUID();
    execute(
      `INSERT INTO social_accounts (id,workspace_id,slug,platform,account_id,account_username,access_token_encrypted,is_active) VALUES ('${account}','${workspace.id}','label-${account}','bluesky','${account}','studio','\\x00',true);`,
    );
    await answerForBluesky(page, account);
    await authenticatePage(page, auth.token, { interfaceMode: "simple" });
    const at = new Date(Date.now() + 300 * 24 * 60 * 60 * 1000);
    at.setUTCHours(18, 15, 0, 0); // 23:45 in the workspace
    const post = await createPublication(request, auth.token, workspace.id, "Late in the year.", {
      social_account_ids: [account],
      scheduled_at: at.toISOString(),
    });

    const primary = page.getByTestId("simple-composer-primary");
    const bar = page.getByTestId("simple-composer-actions");
    const status = page.getByTestId("simple-composer-status");
    const clipped: string[] = [];
    const squeezed: string[] = [];
    const look = async (what: string) => {
      const heights: number[] = [];
      // Three phones; then what a sidebar leaves of a phone on its side, a tablet and half a window.
      for (const width of [375, 390, 414, 768, 844, 932, 1100]) {
        await page.setViewportSize({ width, height: width === 844 ? 390 : 800 });
        // Measure once the new layout stands still, however busy the machine is.
        const height = await bar.evaluate(async (element) => {
          const frame = () => new Promise(requestAnimationFrame);
          let before: number;
          do {
            before = element.getBoundingClientRect().height;
            await frame();
            await frame();
          } while (element.getBoundingClientRect().height !== before);
          return before;
        });
        const seen = await primary.evaluate((button) => {
          const frame = button.getBoundingClientRect();
          const range = document.createRange();
          range.selectNodeContents(button.lastElementChild!);
          const text = range.getBoundingClientRect();
          return {
            label: button.textContent?.trim(),
            whole:
              text.left >= frame.left + 4 &&
              text.right <= frame.right - 4 &&
              text.top >= frame.top &&
              text.bottom <= frame.bottom &&
              frame.left >= 0 &&
              frame.right <= window.innerWidth,
          };
        });
        if (!seen.label || !seen.whole) clipped.push(`${what} ${width}: ${seen.label}`);
        heights.push(height);
        const line = (await status.boundingBox())!;
        if (width >= 768 && (height > 120 || line.width < 200 || line.height > 60))
          squeezed.push(`${what} ${width}: ${height} high, text ${line.width}x${line.height}`);
      }
      return heights.join();
    };
    const languages = "ar de en es fr it ja ko pl pt pt-BR ru tr zh".split(" ");
    // Three pages for each language: on a busy machine one of them takes its time.
    const opened = { timeout: 20_000 };
    for (const language of languages) {
      await page
        .context()
        .addCookies([
          { name: "PARAGLIDE_LOCALE", value: language, url: test.info().project.use.baseURL! },
        ]);
      await page.goto(`/?workspace_id=${empty.id}`);
      await expect(primary).toBeVisible(opened);
      await expect(page.locator("html")).toHaveAttribute("lang", new RegExp(`^${language}`));
      await expect(page.getByTestId("simple-composer-trial-platforms")).toBeVisible();
      await look(`${language} connect`);

      await page.goto(`/?workspace_id=${workspace.id}`);
      await expect(page.locator(`#simple-composer-account-${account}`)).toBeVisible(opened);
      await page.goto(`/publications/${post.id}`);
      const modes = page.getByRole("radio");
      await expect(modes.nth(1)).toBeChecked(opened);
      const scheduled = await look(`${language} schedule`);
      await modes.nth(0).tap();
      const now = await look(`${language} now`);
      await modes.nth(2).tap();
      const queue = await look(`${language} queue`);
      expect([now, queue], `${language}: the bar keeps its height`).toEqual([scheduled, scheduled]);
      await modes.nth(1).tap();
      await expect(primary).toHaveText(/\d/);
      // The draft must have its time again before the next language opens it.
      // It is stored two seconds after the last change, and a busy machine takes longer.
      await expect
        .poll(async () => {
          const saved = await request.get(`/api/v1/publications/${post.id}`, {
            headers: { Authorization: `Bearer ${auth.token}` },
          });
          return ((await saved.json()) as { scheduled_at?: string }).scheduled_at ?? "";
        }, opened)
        .toMatch(/^20\d\d-/);
    }
    // The usual iPhone keeps the buttons on one row, in the languages of the first customers.
    for (const language of ["en", "zh"]) {
      await page
        .context()
        .addCookies([
          { name: "PARAGLIDE_LOCALE", value: language, url: test.info().project.use.baseURL! },
        ]);
      await page.setViewportSize({ width: 390, height: 800 });
      await page.reload();
      await expect(primary).toBeVisible();
      expect((await bar.boundingBox())!.height).toBeLessThan(125);
    }
    // Something to correct brings a longer line and a link: still two rows in all.
    await page.unroute("**/api/v1/capabilities/resolve");
    for (const language of ["en", "fr", "ru"]) {
      await page
        .context()
        .addCookies([
          { name: "PARAGLIDE_LOCALE", value: language, url: test.info().project.use.baseURL! },
        ]);
      await page.reload();
      await expect(page.getByTestId("simple-composer-issues")).toBeVisible();
      await look(`${language} to correct`);
    }
    expect(clipped).toEqual([]);
    expect(squeezed).toEqual([]);
  });

  for (const how of ["a recommended time", "a time of their own"]) {
    test(`a draft remembers ${how} without being scheduled`, async ({ page, request }) => {
      const auth = await registerUser(request, `simple-time-${randomUUID()}@example.com`);
      const workspace = await createWorkspace(request, auth.token, "Remembered time");
      const account = randomUUID();
      execute(
        `INSERT INTO social_accounts (id,workspace_id,slug,platform,account_id,account_username,access_token_encrypted,is_active) VALUES ('${account}','${workspace.id}','time-${account}','bluesky','${account}','studio','\\x00',true);`,
      );
      await answerForBluesky(page, account);
      await authenticatePage(page, auth.token, { interfaceMode: "simple" });
      await page.goto("/");
      await page.getByRole("textbox", { name: "Post text", exact: true }).fill("Remember my time");
      await expect(page).toHaveURL(/\/publications\//);

      const later = page.getByRole("radio", { name: "Schedule for later" });
      const now = page.getByRole("radio", { name: "Publish now" });
      const primary = page.getByTestId("simple-composer-primary");
      const stored = async () => {
        const id = new URL(page.url()).pathname.split("/").pop();
        const response = await request.get(`/api/v1/publications/${id}`, {
          headers: { Authorization: `Bearer ${auth.token}` },
        });
        const post = await response.json();
        return `${post.status} ${post.scheduled_at ? "with" : "without"} a time`;
      };
      await later.tap();
      const choices = page.getByTestId("simple-composer-recommended").getByRole("button");
      if (how === "a recommended time") {
        await expect.poll(() => choices.count()).toBeGreaterThan(1);
        await choices.first().tap();
      } else {
        await page.getByRole("button", { name: "Pick a time", exact: true }).tap();
        const time = page
          .getByTestId("schedule-dialog-shell")
          .getByLabel("Publish time", { exact: true });
        await expect(time).toHaveValue(/\d/);
        await time.fill("23:45");
        await page.keyboard.press("Escape");
      }
      await expect.poll(stored, { timeout: 10_000 }).toBe("draft with a time");
      const label = await primary.innerText();

      await page.reload();
      await expect(later).toBeChecked();
      await expect(primary).toHaveText(label);

      // Publishing now after all: the time leaves the draft too.
      await now.tap();
      await expect.poll(stored, { timeout: 10_000 }).toBe("draft without a time");
      await later.tap();
      await expect(primary).toHaveText(label);
    });
  }

  for (const [device, width, height, left] of [
    ["a phone on its side", 844, 390, 120],
    ["a tablet", 1024, 768, 380],
  ] as const) {
    test(`the line being written stays in view on ${device}`, async ({ page, request }) => {
      await page.setViewportSize({ width, height });
      const auth = await registerUser(request, `simple-wide-${randomUUID()}@example.com`);
      const workspace = await createWorkspace(request, auth.token, "Wide keyboard");
      const account = randomUUID();
      execute(
        `INSERT INTO social_accounts (id,workspace_id,slug,platform,account_id,account_username,access_token_encrypted,is_active) VALUES ('${account}','${workspace.id}','wide-${account}','bluesky','${account}','studio','\\x00',true);`,
      );
      await answerForBluesky(page, account);
      await authenticatePage(page, auth.token, { interfaceMode: "simple" });
      await page.addInitScript(
        ([w, h]) => {
          const viewport = Object.assign(new EventTarget(), { width: w, height: h, offsetTop: 0 });
          Object.defineProperty(window, "visualViewport", { value: viewport });
          Object.assign(window, {
            showKeyboard(visible: number) {
              viewport.height = visible;
              viewport.dispatchEvent(new Event("resize"));
            },
          });
        },
        [width, height] as const,
      );
      const keyboard = (visible: number) =>
        page.evaluate(
          (h) => (window as unknown as { showKeyboard(h: number): void }).showKeyboard(h),
          visible,
        );
      await page.goto("/");
      const text = page.getByRole("textbox", { name: "Post text", exact: true });
      const actions = page.getByTestId("simple-composer-actions");
      await expect(actions).toBeVisible();
      await text.tap();
      const before = await page.getByTestId("simple-composer-scroll").boundingBox();
      await keyboard(left);
      await expect(actions).toBeHidden();

      // Where the caret's line is, in the part of the screen the keyboard leaves.
      const line = () =>
        page.evaluate(() => {
          const range = window.getSelection()!.getRangeAt(0).cloneRange();
          range.setStart(range.endContainer, Math.max(0, range.endOffset - 1));
          const { top, bottom } = range.getBoundingClientRect();
          return { top, bottom };
        });
      for (let n = 1; n <= 9; n += 1) {
        await page.keyboard.type(`Line ${n}`);
        await expect
          .poll(async () => {
            const { top, bottom } = await line();
            return top >= 0 && bottom <= left ? "in view" : `${top} to ${bottom}`;
          })
          .toBe("in view");
        if (n < 9) await page.keyboard.press("Enter");
      }

      await text.blur();
      await keyboard(height);
      await expect(actions).toBeVisible();
      expect(await page.getByTestId("simple-composer-scroll").boundingBox()).toEqual(before);
    });
  }

  test("one press opens the phone's files, and the page never speaks of dragging", async ({
    page,
    request,
  }) => {
    const auth = await registerUser(request, `simple-files-${randomUUID()}@example.com`);
    const workspace = await createWorkspace(request, auth.token, "Simple files");
    const account = randomUUID();
    execute(
      `INSERT INTO social_accounts (id,workspace_id,slug,platform,account_id,account_username,access_token_encrypted,is_active) VALUES ('${account}','${workspace.id}','files-${account}','bluesky','${account}','studio','\\x00',true);`,
    );
    await answerForBluesky(page, account);
    await authenticatePage(page, auth.token, { interfaceMode: "simple" });
    await page.goto("/");
    const chip = page.locator(`#simple-composer-account-${account}`);
    if ((await chip.getAttribute("aria-pressed")) !== "true") await chip.tap();
    const add = page.getByTestId("simple-composer-add-media");
    await expect(add).toContainText("Photos and videos both work. You can pick several at once.");
    await expect(page.getByTestId("simple-composer")).not.toContainText(/drag|drop/i);
    const chooser = page.waitForEvent("filechooser");
    await add.tap();
    const files = await chooser;
    expect(files.isMultiple()).toBe(true);
    await expect(page.getByRole("dialog")).toHaveCount(0);

    // A large file takes a while. The line at the foot says so, also once there is text to post.
    let release = () => {};
    const held = new Promise<void>((resolve) => (release = resolve));
    await page.route("**/api/v1/media/upload-session", async (route) => {
      await held;
      await route.continue();
    });
    await files.setFiles("tests/app/fixtures/product-demos/estrela-28.jpg");
    const status = page.getByTestId("simple-composer-status");
    await expect(status).toHaveText("Uploading…");
    const text = page.getByRole("textbox", { name: "Post text", exact: true });
    await text.fill("Tram 28.");
    await expect(page.getByTestId("simple-composer-primary")).toBeDisabled();
    await expect(status).toHaveText("Uploading…");
    release();
    await expect(status).toHaveText("Ready to post.");
    // The text field can be out of sight on a phone, so the line says when it was left empty and
    // leads there. The post can go out as it is.
    await text.fill("");
    await expect(status).toContainText("No text yet. You can post without it.");
    await expect(page.getByTestId("simple-composer-primary")).toBeEnabled();
    await page.getByRole("heading", { name: "New post", exact: true }).scrollIntoViewIfNeeded();
    await status.getByRole("button", { name: "Write text", exact: true }).tap();
    await expect(text).toBeFocused();
    await expect(text).toBeInViewport();
    await text.fill("Tram 28.");
    await expect(status).toHaveText("Ready to post.");
    await expect(page.getByTestId("composer-media-actions")).toBeVisible();
    // The label beside the pencil stays on one line.
    const label = page.getByTestId("composer-media-actions").getByText("Edit", { exact: true });
    expect((await label.boundingBox())!.height).toBeLessThan(30);

    // Files that are already in PostCC have a way of their own.
    await page.getByTestId("simple-composer-open-library").tap();
    const library = page.getByRole("dialog");
    await expect(library).toBeVisible();
    await expect(library).not.toContainText(/drag|drop|megapixel|GiB/i);
  });
});
