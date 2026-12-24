import { expect, test, type Page } from "@playwright/test";
import { randomUUID } from "node:crypto";
import { authenticatePage, createPublication, createWorkspace, registerUser } from "./helpers";
import { execute } from "./database";

test.use({ viewport: { width: 390, height: 844 }, reducedMotion: "reduce" });

async function openPosts(page: Page, request: Parameters<typeof registerUser>[0]) {
  const { token } = await registerUser(request, `mobile-more-${randomUUID()}@example.com`);
  const workspace = await createWorkspace(request, token, "Phone studio");
  await authenticatePage(page, token);
  await page.goto(`/publications?workspace=${workspace.id}`);
  const more = page.getByRole("button", { name: "More", exact: true });
  await expect(more).toBeVisible();
  return more;
}

test("releasing the press that opens More keeps its main list, which leads to Links", async ({
  page,
  request,
}) => {
  // A height at which a row, not a group's name, lies under the press.
  await page.setViewportSize({ width: 390, height: 700 });
  const more = await openPosts(page, request);
  const box = (await more.boundingBox())!;
  const point = { x: box.x + box.width / 2, y: box.y + box.height / 2 };
  const menu = page.getByRole("menu");

  await page.mouse.move(point.x, point.y);
  await page.mouse.down();
  // The sheet opens over its trigger, so the release lands on a row.
  await expect
    .poll(() =>
      page.evaluate(
        ({ x, y }) => Boolean(document.elementFromPoint(x, y)?.closest('[role="menuitem"]')),
        point,
      ),
    )
    .toBe(true);
  await page.mouse.up();

  await expect(menu.getByRole("menuitem", { name: "Profile", exact: true })).toBeVisible();
  await expect(menu.getByRole("menuitem", { name: "Back", exact: true })).toHaveCount(0);

  if (process.env.OPENPOST_CAPTURE_LINKS)
    await page.screenshot({ path: "tmp/links-ux-mockups/more-mobile.png", animations: "disabled" });
  await menu.getByRole("menuitem", { name: "Links", exact: true }).click();
  await expect(page).toHaveURL(/\/analytics\/links/);
  await expect(menu).toHaveCount(0);
});

test.describe("touch", () => {
  test.use({ hasTouch: true });

  test("a tap opens the More list and a second tap opens Profile", async ({ page, request }) => {
    const more = await openPosts(page, request);
    const menu = page.getByRole("menu");
    await more.tap();
    const profile = menu.getByRole("menuitem", { name: "Profile", exact: true });
    await expect(profile).toBeVisible();
    await expect(menu.getByRole("menuitem", { name: "Back", exact: true })).toHaveCount(0);

    await profile.tap();
    await expect(menu.getByRole("menuitem", { name: "Back", exact: true })).toBeVisible();
  });
});

test("All features adds pages to More and leaves the phone bar and the start page", async ({
  page,
  request,
}) => {
  const { token } = await registerUser(request, `mobile-all-${randomUUID()}@example.com`);
  const workspace = await createWorkspace(request, token, "Phone studio");
  await authenticatePage(page, token, { interfaceMode: "simple" });
  // The hosted service starts on Home; this server would open the publish page.
  await page.addInitScript(() => localStorage.setItem("openpost-landing", "posts"));
  await page.goto(`/publications?workspace=${workspace.id}`);
  const bar = page.getByRole("navigation", { name: "Primary navigation" });
  const tabs = ["Home", "Posts", "New", "Media", "More"];
  await expect(bar.getByRole("listitem")).toHaveText(tabs);

  await bar.getByRole("button", { name: "More", exact: true }).click();
  const menu = page.getByRole("menu");
  await expect(menu.getByRole("menuitem", { name: "Automations", exact: true })).toHaveCount(0);
  await menu.getByRole("menuitem", { name: "All features", exact: true }).click();
  await expect(menu.getByRole("menuitem", { name: "Automations", exact: true })).toBeVisible();
  await expect(menu.getByRole("menuitem", { name: "Inbox", exact: true })).toBeVisible();
  await expect(menu.getByRole("menuitem", { name: "Media", exact: true })).toHaveCount(0);
  await page.keyboard.press("Escape");
  await expect(bar.getByRole("listitem")).toHaveText(tabs);

  await page.goto("/");
  await expect(page).toHaveURL(/\/home/);
  await expect(bar.getByRole("listitem")).toHaveText(tabs);
  await expect(bar.getByRole("link", { name: "Home", exact: true })).toHaveAttribute(
    "aria-current",
    "page",
  );
});

test("the short navigation keeps Media on the phone bar and Help under More", async ({
  page,
  request,
}) => {
  const { token } = await registerUser(request, `mobile-simple-${randomUUID()}@example.com`);
  const workspace = await createWorkspace(request, token, "Phone studio");
  await authenticatePage(page, token, { interfaceMode: "simple" });
  await page.goto(`/publications?workspace=${workspace.id}`);
  const bar = page.getByRole("navigation", { name: "Primary navigation" });
  await expect(bar.getByRole("listitem")).toHaveText(["Home", "Posts", "New", "Media", "More"]);

  await bar.getByRole("link", { name: "Media", exact: true }).click();
  await expect(page).toHaveURL(/\/media/);
  await expect(bar.getByRole("link", { name: "Media", exact: true })).toHaveAttribute(
    "aria-current",
    "page",
  );
  await expect(bar.getByRole("button", { name: "More", exact: true })).not.toHaveAttribute(
    "aria-current",
  );

  await bar.getByRole("button", { name: "More", exact: true }).click();
  const menu = page.getByRole("menu");
  await expect(menu.getByRole("menuitem", { name: "Help", exact: true })).toHaveAttribute(
    "href",
    "https://getpostcc.com/help/",
  );
  await expect(menu.getByRole("menuitem", { name: "Media", exact: true })).toHaveCount(0);
});

test.describe("installing the app", () => {
  /** Signs in to a workspace whose first post is still to come, or is out. */
  async function signIn(
    page: Page,
    request: Parameters<typeof registerUser>[0],
    { published }: { published: boolean },
  ) {
    const { token } = await registerUser(request, `mobile-install-${randomUUID()}@example.com`);
    const workspace = await createWorkspace(request, token, "Phone studio");
    if (published) {
      const post = await createPublication(request, token, workspace.id, "Already out");
      execute(
        `UPDATE publications SET status = 'scheduled', scheduled_at = now() + interval '1 day' WHERE id = '${post.id}'`,
      );
    }
    await authenticatePage(page, token, { interfaceMode: "simple" });
    return `/home?workspace=${workspace.id}`;
  }

  /** What a browser that can install apps sends once the app is running. */
  async function offerInstall(page: Page) {
    await page.evaluate(() => {
      const event = Object.assign(new Event("beforeinstallprompt", { cancelable: true }), {
        prompt: async () => {
          (window as Window & { installPrompted?: boolean }).installPrompted = true;
        },
        userChoice: Promise.resolve({ outcome: "accepted" }),
      });
      window.dispatchEvent(event);
    });
  }

  test("is not mentioned on the way to the first post", async ({ page, request }) => {
    const home = await signIn(page, request, { published: false });
    for (const path of [home, "/accounts", "/"]) {
      await page.goto(path);
      await expect(page.getByRole("navigation", { name: "Primary navigation" })).toBeVisible();
      await offerInstall(page);
      await page.waitForLoadState("networkidle");
      await expect(page.getByText("Install PostCC?", { exact: true })).toHaveCount(0);
    }
  });

  test("is offered at the end of Home once a post is on its way, over nothing", async ({
    page,
    request,
  }) => {
    await page.goto(await signIn(page, request, { published: true }));
    await expect(page.getByTestId("home-upcoming")).toBeVisible();
    await offerInstall(page);
    const card = page.getByTestId("home-install");
    await expect(card.getByText("Install PostCC?", { exact: true })).toBeVisible();
    await expect(card.getByText("Open it from your home screen like an app.")).toBeVisible();
    // It is the last thing in the page and never floats above it.
    const place = await card.evaluate((element) => {
      const last = [...element.parentElement!.children].filter(
        (sibling) => sibling.getBoundingClientRect().height > 0,
      );
      let floating = false;
      for (let node: Element | null = element; node; node = node.parentElement)
        if (["fixed", "sticky"].includes(getComputedStyle(node).position)) floating = true;
      return { last: last.at(-1) === element, floating };
    });
    expect(place).toEqual({ last: true, floating: false });

    await card.getByRole("button", { name: "Install app", exact: true }).click();
    await expect
      .poll(() =>
        page.evaluate(() => (window as Window & { installPrompted?: boolean }).installPrompted),
      )
      .toBe(true);
    await expect(card).toHaveCount(0);
    // Answered once: the next visit does not ask again.
    await page.reload();
    await expect(page.getByTestId("home-upcoming")).toBeVisible();
    await offerInstall(page);
    await page.waitForLoadState("networkidle");
    await expect(card).toHaveCount(0);
  });

  test.describe("iPhone", () => {
    test.use({
      userAgent:
        "Mozilla/5.0 (iPhone; CPU iPhone OS 18_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.5 Mobile/15E148 Safari/604.1",
    });

    test("explains Add to Home Screen, which has no install prompt", async ({ page, request }) => {
      await page.goto(await signIn(page, request, { published: true }));
      const card = page.getByTestId("home-install");
      await expect(card.getByText("Add PostCC to your home screen", { exact: true })).toBeVisible();
      await expect(card.getByText("Tap Share, then Add to Home Screen.")).toBeVisible();
      await card.getByRole("button", { name: "Dismiss", exact: true }).click();
      await page.reload();
      await expect(page.getByTestId("home-upcoming")).toBeVisible();
      await expect(card).toHaveCount(0);
    });
  });
});
