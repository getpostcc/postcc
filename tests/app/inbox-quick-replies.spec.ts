import { randomUUID } from "node:crypto";
import { expect, test, type APIRequestContext } from "@playwright/test";
import { authenticatePage, createPublication, createWorkspace, registerUser } from "./helpers";
import { execute } from "./database";

async function savedReplies(request: APIRequestContext, token: string, workspace: string) {
  const response = await request.get(`/api/v1/workspaces/${workspace}/saved-replies`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  expect(response.ok()).toBe(true);
  return (await response.json()) as { id: string; title: string; body: string }[];
}

test("A reply is saved as a quick reply, put into another reply, changed and deleted", async ({
  page,
  request,
}) => {
  test.setTimeout(120_000);
  const auth = await registerUser(request, `quick-replies-${randomUUID()}@example.com`);
  const workspace = await createWorkspace(request, auth.token, "Quick replies");
  const publication = await createPublication(request, auth.token, workspace.id, "Launch day");
  const account = randomUUID();
  const rendition = randomUUID();
  const first = randomUUID();
  const second = randomUUID();
  const comment = (id: string, author: string, body: string, minutesAgo: number) =>
    `INSERT INTO engagement_items(id,workspace_id,social_account_id,rendition_id,platform,remote_id,kind,body,author_name,can_reply,remote_created_at,last_seen_at) VALUES('${id}','${workspace.id}','${account}','${rendition}','bluesky','${id}','comment','${body}','${author}',true,now() - interval '${minutesAgo} minutes',CURRENT_TIMESTAMP);`;
  execute(`
    INSERT INTO social_accounts(id,workspace_id,slug,platform,account_id,account_username,access_token_encrypted,is_active) VALUES
      ('${account}','${workspace.id}','${account}','bluesky','did:plc:quick','quick.bsky.social','\\x00',true);
    INSERT INTO account_features(social_account_id,workspace_id,feature,enabled,decided_at) VALUES
      ('${account}','${workspace.id}','engagement',true,CURRENT_TIMESTAMP);
    INSERT INTO renditions(id,publication_id,social_account_id,target_key,platform,profile,status,external_id,external_url) VALUES
      ('${rendition}','${publication.id}','${account}','post','bluesky','short_text','published','${rendition}','https://bsky.app/profile/quick.bsky.social/post/3quick');
    ${comment(first, "Ada", "Loved this one", 10)}
    ${comment(second, "Grace", "When is the next video?", 20)}
  `);
  await authenticatePage(page, auth.token);
  const errors: string[] = [];
  page.on("pageerror", (error) => errors.push(error.message));
  await page.route("**/api/v1/engagement/refresh", (route) =>
    route.fulfill({ json: { status: "queued", queued: 0, job_ids: [] } }),
  );
  await page.goto("/inbox/engagement");
  const row = (id: string) => page.locator(`[data-engagement-id="${id}"]`);
  const box = (id: string) => row(id).getByRole("textbox", { name: "Write a reply…", exact: true });
  const openMenu = (id: string) => row(id).getByTestId("quick-replies-trigger").click();
  const menu = page.getByRole("menu");
  const dialog = page.getByTestId("quick-replies-dialog");

  // Nothing is saved yet, and an empty reply cannot be saved.
  await row(first).getByRole("button", { name: "Reply", exact: true }).click();
  await openMenu(first);
  await expect(menu).toContainText("Save answers you give often");
  await expect(menu.getByTestId("quick-reply-option")).toHaveCount(0);
  await expect(menu.getByRole("menuitem", { name: /Save this reply/ })).toHaveAttribute(
    "aria-disabled",
    "true",
  );
  await page.keyboard.press("Escape");

  // Save the reply being written; it stays in the box to be sent.
  await box(first).fill("Thank you for watching!");
  await openMenu(first);
  await menu.getByRole("menuitem", { name: "Save this reply" }).click();
  await expect(dialog.getByRole("heading", { name: "New quick reply" })).toBeVisible();
  await expect(dialog.getByRole("textbox", { name: "Reply text" })).toHaveValue(
    "Thank you for watching!",
  );
  const save = dialog.getByRole("button", { name: "Save", exact: true });
  await expect(save).toBeDisabled();
  await dialog.getByRole("textbox", { name: "Name" }).fill("Thanks");
  await save.click();
  await expect(dialog).toHaveCount(0);
  await expect(page.getByText("Saved to quick replies")).toBeVisible();
  await expect(box(first)).toHaveValue("Thank you for watching!");
  await expect
    .poll(async () => await savedReplies(request, auth.token, workspace.id))
    .toMatchObject([{ title: "Thanks", body: "Thank you for watching!" }]);
  await row(first).getByRole("button", { name: "Cancel", exact: true }).click();

  // In another reply the saved answer fills the empty box, then follows what is written.
  await row(second).getByRole("button", { name: "Reply", exact: true }).click();
  await expect(box(second)).toHaveValue("");
  await openMenu(second);
  await expect(menu.getByTestId("quick-reply-option")).toHaveCount(1);
  await menu.getByRole("menuitem", { name: /Thanks/ }).click();
  await expect(box(second)).toHaveValue("Thank you for watching!");
  await expect(row(second).getByRole("button", { name: "Send reply", exact: true })).toBeEnabled();
  await box(second).fill("Next week.  ");
  await openMenu(second);
  await menu.getByRole("menuitem", { name: /Thanks/ }).click();
  await expect(box(second)).toHaveValue("Next week.\nThank you for watching!");

  // A name is used once; the list changes and deletes what is saved.
  await openMenu(second);
  await menu.getByRole("menuitem", { name: "Manage quick replies" }).click();
  await expect(dialog.getByTestId("quick-replies-list").getByRole("listitem")).toHaveCount(1);
  await dialog.getByRole("button", { name: "New quick reply" }).click();
  await dialog.getByRole("textbox", { name: "Name" }).fill("thanks");
  await dialog.getByRole("textbox", { name: "Reply text" }).fill("Thanks again");
  await save.click();
  await expect(dialog.getByRole("alert")).toContainText("already uses this name");
  await dialog.getByRole("button", { name: "Cancel", exact: true }).click();
  await dialog.getByRole("button", { name: "Edit Thanks", exact: true }).click();
  await expect(dialog.getByRole("heading", { name: "Edit quick reply" })).toBeVisible();
  await dialog.getByRole("textbox", { name: "Reply text" }).fill("Thanks a lot!");
  await save.click();
  await expect(dialog.getByTestId("quick-replies-list")).toContainText("Thanks a lot!");
  expect(await savedReplies(request, auth.token, workspace.id)).toMatchObject([
    { title: "Thanks", body: "Thanks a lot!" },
  ]);
  // The reply already written keeps the text it was given.
  await expect(box(second)).toHaveValue("Next week.\nThank you for watching!");

  await dialog.getByRole("button", { name: "Delete Thanks", exact: true }).click();
  await expect(dialog).toContainText("Delete “Thanks”?");
  await dialog.getByRole("button", { name: "Delete", exact: true }).click();
  await expect(dialog).toContainText("Save answers you give often");
  expect(await savedReplies(request, auth.token, workspace.id)).toEqual([]);
  await dialog.getByRole("button", { name: "Done", exact: true }).click();
  await openMenu(second);
  await expect(menu.getByTestId("quick-reply-option")).toHaveCount(0);
  expect(errors).toEqual([]);
});
