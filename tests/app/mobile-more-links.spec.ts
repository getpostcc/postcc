import { expect, test, type Page } from "@playwright/test";
import { randomUUID } from "node:crypto";
import { authenticatePage, createWorkspace, registerUser } from "./helpers";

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

test.describe("install invitation", () => {
  async function signIn(page: Page, request: Parameters<typeof registerUser>[0]) {
    const { token } = await registerUser(request, `mobile-install-${randomUUID()}@example.com`);
    const workspace = await createWorkspace(request, token, "Phone studio");
    await authenticatePage(page, token, { interfaceMode: "simple" });
    return `/home?workspace=${workspace.id}`;
  }

  test("offers to install once after sign-in where the browser can", async ({ page, request }) => {
    const home = await signIn(page, request);
    await page.goto(home);
    await expect(page.getByTestId("home-guide")).toBeVisible();
    // The browser offers installation once the app is running.
    await page.evaluate(() => {
      const event = Object.assign(new Event("beforeinstallprompt", { cancelable: true }), {
        prompt: async () => {
          (window as Window & { installPrompted?: boolean }).installPrompted = true;
        },
        userChoice: Promise.resolve({ outcome: "accepted" }),
      });
      window.dispatchEvent(event);
    });
    const invitation = page.getByText("Install PostCC?", { exact: true });
    await expect(invitation).toBeVisible();
    await expect(page.getByText("Open it from your home screen like an app.")).toBeVisible();
    await page.getByRole("button", { name: "Install app", exact: true }).click();
    await expect
      .poll(() =>
        page.evaluate(() => (window as Window & { installPrompted?: boolean }).installPrompted),
      )
      .toBe(true);

    await page.reload();
    await page.waitForTimeout(3_500);
    await expect(invitation).toHaveCount(0);
  });

  test.describe("iPhone", () => {
    test.use({
      userAgent:
        "Mozilla/5.0 (iPhone; CPU iPhone OS 18_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.5 Mobile/15E148 Safari/604.1",
    });

    test("explains Add to Home Screen, which has no install prompt", async ({ page, request }) => {
      await page.goto(await signIn(page, request));
      await expect(page.getByText("Add PostCC to your home screen", { exact: true })).toBeVisible();
      await expect(page.getByText("Tap Share, then Add to Home Screen.")).toBeVisible();
    });
  });
});
