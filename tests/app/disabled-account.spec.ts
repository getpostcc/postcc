import { randomUUID } from "node:crypto";
import { expect, test, type Page } from "@playwright/test";
import { execute } from "./database";
import { createWorkspace, password, registerUser } from "./helpers";

test.use({ locale: "zh-CN", viewport: { width: 390, height: 844 } });

async function signIn(page: Page, email: string) {
  await page.getByLabel("邮箱", { exact: true }).fill(email);
  await page.getByLabel("密码", { exact: true }).fill(password);
  await page.getByRole("button", { name: "登录", exact: true }).click();
}

// An operator turns the account off while its owner is signed in, and on again.
test("a disabled account is signed out, reads why, and comes back as it was", async ({
  page,
  request,
}) => {
  const email = `disabled-${randomUUID()}@example.com`;
  const { token } = await registerUser(request, email);
  await createWorkspace(request, token, "Night ferry");
  await page.goto("/login");
  await signIn(page, email);
  await expect(page).not.toHaveURL(/login/);

  execute(`UPDATE users SET disabled_at=now(), disabled_reason='security' WHERE email='${email}';`);
  await page.goto("/publications");
  await expect(page).toHaveURL(/login/);
  await signIn(page, email);
  const reason = page.getByText("这个账号已停用。想恢复使用，请写信给 support@getpostcc.com。");
  await expect(reason).toBeInViewport();
  await page.screenshot({ path: test.info().outputPath("disabled.png") });

  execute(`UPDATE users SET disabled_at=NULL, disabled_reason=NULL WHERE email='${email}';`);
  await signIn(page, email);
  await expect(page).not.toHaveURL(/login/);
  await page.goto("/home");
  await expect(page.getByText("Night ferry").first()).toBeVisible();
});
