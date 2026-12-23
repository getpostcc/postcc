import { randomUUID } from "node:crypto";
import { expect, test, type APIRequestContext } from "@playwright/test";
import { addWorkspaceMember, authenticatePage, createWorkspace, registerUser } from "./helpers";

async function listWebhooks(request: APIRequestContext, token: string, workspace: string) {
  const response = await request.get(`/api/v1/workspaces/${workspace}/webhooks`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  expect(response.ok()).toBe(true);
  return ((await response.json()).webhooks ?? []) as {
    id: string;
    url: string;
    event_types: string[];
  }[];
}

test("An admin adds a webhook, sees its secret once, tests it and deletes it", async ({
  page,
  request,
}) => {
  test.setTimeout(120_000);
  const auth = await registerUser(request, `webhooks-${randomUUID()}@example.com`);
  const workspace = await createWorkspace(request, auth.token, "Seaside Studio");
  await authenticatePage(page, auth.token);
  const errors: string[] = [];
  page.on("pageerror", (error) => errors.push(error.message));
  // The test request leaves the server for the address, so the browser test answers for it.
  const tested: string[] = [];
  let deliveries: Record<string, unknown>[] = [];
  await page.route("**/api/v1/workspaces/*/webhooks/*/test", (route) => {
    const id = new URL(route.request().url()).pathname.split("/").at(-2) ?? "";
    tested.push(id);
    deliveries = [
      {
        id: "d3",
        webhook_id: id,
        event_type: "ping",
        status: "pending",
        response_status: 0,
        attempts: 0,
        created_at: "2054-10-07T09:02:00Z",
      },
      {
        id: "d2",
        webhook_id: id,
        event_type: "post.failed",
        status: "failed",
        response_status: 500,
        attempts: 3,
        created_at: "2054-10-07T09:01:00Z",
      },
      {
        id: "d1",
        webhook_id: id,
        event_type: "post.published",
        status: "delivered",
        response_status: 204,
        attempts: 1,
        created_at: "2054-10-07T09:00:00Z",
        delivered_at: "2054-10-07T09:00:01Z",
      },
      {
        id: "d0",
        webhook_id: id,
        event_type: "post.scheduled",
        status: "failed",
        response_status: 0,
        attempts: 1,
        created_at: "2054-10-07T08:00:00Z",
      },
    ];
    return route.fulfill({ status: 202, json: { delivery_id: "d3" } });
  });
  await page.route("**/api/v1/workspaces/*/webhooks/deliveries**", (route) =>
    route.fulfill({ json: deliveries }),
  );

  // The Developer page is reached from the assistant page in the simple interface.
  await page.goto("/settings?tab=assistant");
  await page.getByTestId("assistant-developer-link").click();
  const section = page.getByTestId("workspace-webhooks");
  // The guides open the developer documentation in the page's language.
  await expect(section.getByTestId("webhook-docs-link")).toHaveAttribute(
    "href",
    "https://docs.getpostcc.com/webhooks/",
  );
  await expect(page.getByTestId("token-docs-link")).toHaveAttribute(
    "href",
    "https://docs.getpostcc.com/tokens/",
  );
  await expect(page.getByRole("heading", { name: "API tokens", exact: true })).toBeVisible();
  await expect(section).toContainText("a post in Seaside Studio");
  await expect(section).toContainText("No webhooks yet.");
  const address = section.getByRole("textbox", { name: "Address" });
  const add = section.getByTestId("webhook-add");
  const event = (name: string) => section.getByRole("checkbox", { name, exact: true });

  // Published and failed are chosen to begin with; an address must be https.
  await expect(event("Post published")).toBeChecked();
  await expect(event("Publishing failed")).toBeChecked();
  await expect(event("Post scheduled")).not.toBeChecked();
  await expect(event("Schedule cancelled")).not.toBeChecked();
  await expect(add).toBeDisabled();
  await address.fill("http://8.8.8.8/hook");
  await expect(add).toBeDisabled();
  await address.fill("https://8.8.8.8/hook");
  await expect(add).toBeEnabled();
  await event("Post published").uncheck();
  await event("Publishing failed").uncheck();
  await expect(add).toBeDisabled();
  await event("Post scheduled").check();
  await event("Post published").check();

  // An address inside the server's own network is refused with the reason.
  await address.fill("https://127.0.0.1/hook");
  await add.click();
  await expect(section.getByRole("alert")).toContainText(
    "public address that starts with https://",
  );
  expect(await listWebhooks(request, auth.token, workspace.id)).toEqual([]);

  await address.fill("https://8.8.8.8/hook");
  await add.click();
  const secret = section.getByRole("textbox", { name: "Signing secret" });
  await expect(secret).toHaveValue(/^whsec_.{40,}$/);
  await expect(section.getByTestId("webhook-secret")).toContainText("will not be shown again");
  await expect(address).toHaveValue("");
  const row = section.getByTestId("webhook-list").getByRole("listitem");
  await expect(row).toHaveCount(1);
  await expect(row).toContainText("https://8.8.8.8/hook");
  // Events read in the form's order, not the stored one.
  await expect(row).toContainText("Post published · Post scheduled");
  const saved = await listWebhooks(request, auth.token, workspace.id);
  expect(saved).toMatchObject([
    { url: "https://8.8.8.8/hook", event_types: ["post.published", "post.scheduled"] },
  ]);

  // A test request is sent for this webhook, and what was sent is listed with its result.
  await expect(section).toContainText("Nothing has been sent yet.");
  await row.getByRole("button", { name: "Send test", exact: true }).click();
  await expect(page.getByText("Test request sent.")).toBeVisible();
  expect(tested).toEqual([saved[0].id]);
  const sent = section.getByTestId("webhook-deliveries").getByRole("listitem");
  await expect(sent).toHaveCount(4);
  await expect(sent.nth(0)).toContainText("Test request");
  await expect(sent.nth(0)).toContainText("Pending");
  await expect(sent.nth(1)).toContainText("Publishing failed");
  await expect(sent.nth(1)).toContainText("Failed · HTTP 500");
  await expect(sent.nth(1)).toContainText("Tried 3 times");
  await expect(sent.nth(2)).toContainText("Post published");
  await expect(sent.nth(2)).toContainText("Delivered · HTTP 204");
  await expect(sent.nth(2)).not.toContainText("Tried");
  await expect(sent.nth(3)).toContainText("Address not reached");

  // The secret is gone after a reload; the webhook stays.
  await page.reload();
  await expect(row).toContainText("https://8.8.8.8/hook");
  await expect(section.getByTestId("webhook-secret")).toHaveCount(0);
  await expect(page.locator("body")).not.toContainText("whsec_");

  await row.getByRole("button", { name: "Delete", exact: true }).click();
  const confirm = page.getByRole("dialog");
  await expect(confirm).toContainText("Delete this webhook?");
  await expect(confirm).toContainText("https://8.8.8.8/hook");
  await confirm.getByRole("button", { name: "Delete", exact: true }).click();
  await expect(section).toContainText("No webhooks yet.");
  expect(await listWebhooks(request, auth.token, workspace.id)).toEqual([]);
  expect(errors).toEqual([]);
});

test("Someone who is not an admin is told that admins manage webhooks", async ({
  page,
  request,
}) => {
  const owner = await registerUser(request, `webhooks-owner-${randomUUID()}@example.com`);
  const workspace = await createWorkspace(request, owner.token, "Seaside Studio");
  const editor = await addWorkspaceMember(
    request,
    owner.token,
    workspace.id,
    `webhooks-editor-${randomUUID()}@example.com`,
    "editor",
  );
  const calls: string[] = [];
  page.on("request", (req) => {
    if (new URL(req.url()).pathname.includes("/webhooks")) calls.push(req.url());
  });
  await authenticatePage(page, editor.token);
  await page.goto("/settings?tab=developer");
  await expect(page.getByText("Admins of this Workspace manage its webhooks.")).toBeVisible();
  await expect(page.getByTestId("workspace-webhooks")).toHaveCount(0);
  // The page does not ask for what the server would refuse.
  expect(calls).toEqual([]);
  const refused = await request.get(`/api/v1/workspaces/${workspace.id}/webhooks`, {
    headers: { Authorization: `Bearer ${editor.token}` },
  });
  expect(refused.status()).toBe(403);
});
