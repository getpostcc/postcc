import { randomUUID } from "node:crypto";
import { readFileSync } from "node:fs";
import path from "node:path";
import { expect, test, type Page } from "@playwright/test";
import { e2ePort, execute } from "./database";

const siteScript = readFileSync(
  path.join(import.meta.dirname, "../../apps/site/src/site.js"),
  "utf8",
);

// Two pages of the website with its real script. Its links to the app go to
// the server under test.
async function openWebsite(page: Page) {
  await page.route("https://getpostcc.com/**", (route) =>
    new URL(route.request().url()).pathname === "/site.js"
      ? route.fulfill({ contentType: "text/javascript", body: siteScript })
      : route.fulfill({
          contentType: "text/html",
          body: `<!doctype html><title>PostCC</title><a href="/pricing/">Pricing</a>
            <a href="https://app.getpostcc.com/register">Start</a><script src="/site.js" defer></script>`,
        }),
  );
  await page.route("https://app.getpostcc.com/**", (route) => {
    const address = new URL(route.request().url());
    return route.fulfill({
      contentType: "text/html",
      body: `<script>location.replace(${JSON.stringify(`http://127.0.0.1:${e2ePort}${address.pathname}${address.search}`)})</script>`,
    });
  });
  await page.goto(
    "https://getpostcc.com/channels/youtube/?utm_source=Newsletter&utm_campaign=January",
    {
      referer: "https://www.reddit.com/",
    },
  );
  await page.getByRole("link", { name: "Pricing" }).click();
  await expect(page).toHaveURL("https://getpostcc.com/pricing/");
  await page.getByRole("link", { name: "Start" }).click();
  await expect(page).toHaveURL(new RegExp(`:${e2ePort}/register`));
}

async function signUp(page: Page): Promise<string> {
  const email = `origin-${randomUUID()}@example.com`;
  await page.getByLabel("Email").fill(email);
  await page.getByLabel("Password", { exact: true }).fill("Password-1234");
  await page.getByLabel("Confirm password").fill("Password-1234");
  await page.getByRole("button", { name: "Create account" }).click();
  await expect(page).not.toHaveURL(/register/);
  return execute(
    `SELECT concat_ws('|', surface, method, coalesce(source,'unknown'), campaign, referrer, landing_page) FROM user_sign_ups WHERE user_id=(SELECT id FROM users WHERE email='${email}');`,
  ).trim();
}

test("a new account records the first page of the website and what led there", async ({
  page,
  context,
}) => {
  await openWebsite(page);
  expect(await signUp(page)).toBe("web|email|newsletter|january|reddit.com|/channels/youtube/");
  expect(await context.cookies("https://getpostcc.com")).toEqual([]);
});

test("nothing is kept when the browser asks not to be tracked", async ({ page }) => {
  await page.addInitScript(() =>
    Object.defineProperty(navigator, "globalPrivacyControl", { value: true }),
  );
  await openWebsite(page);
  expect(new URL(page.url()).search).toBe("");
  expect(await signUp(page)).toBe("web|email|unknown|||");
});

test("a sign-in with Google that failed does not hide where the person came from", async ({
  page,
}) => {
  // Where the server sends the browser back to, see loginErrorRedirect.
  await page.goto(
    "/login?from_page=%2Fchannels%2Fyoutube%2F&from_site=www.youtube.com&oidc_error=Identity+provider+sign-in+was+cancelled.",
    { referer: "https://accounts.google.com/" },
  );
  await page.locator('a[href^="/register"]').click();
  await expect(page).toHaveURL(/register/);
  expect(await signUp(page)).toBe("web|email|youtube||youtube.com|/channels/youtube/");
});
