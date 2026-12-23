import type { components } from "@openpost/api-contract";
import type { APIRequestContext, Locator, Page } from "@playwright/test";
import { expect } from "@playwright/test";

export async function expectPostText(
  editor: Locator,
  text: string,
  options: { timeout?: number } = {},
) {
  await expect
    .poll(
      () =>
        editor.evaluate((element) => {
          function read(node: Node): string {
            if (node.nodeType === Node.TEXT_NODE) return node.textContent ?? "";
            if (node instanceof HTMLBRElement)
              return node.classList.contains("ProseMirror-trailingBreak") ? "" : "\n";
            return Array.from(node.childNodes, read).join("");
          }
          return Array.from(element.children, read).join("\n");
        }),
      options,
    )
    .toBe(text);
}

export const password = "password-1234";

function registrationHash(seed: string): number {
  let hash = 0;
  for (const char of seed) {
    hash = (hash * 31 + char.charCodeAt(0)) >>> 0;
  }
  return hash;
}

export async function registerUser(request: APIRequestContext, email: string) {
  const hash = registrationHash(email);
  const clientIP = `198.18.${(hash >>> 8) & 255}.${hash & 255 || 1}`;
  const register = await request.post("/api/v1/auth/register", {
    headers: { "X-Forwarded-For": clientIP },
    data: { email, username: `e2e-${hash.toString(36)}`, password },
  });
  if (!register.ok()) {
    throw new Error(`registration failed with ${register.status()}: ${await register.text()}`);
  }

  const auth = await register.json();
  expect(auth.token).toBeTruthy();
  return auth as { token: string };
}

export async function createWorkspace(request: APIRequestContext, token: string, name: string) {
  const workspace = await request.post("/api/v1/workspaces", {
    headers: { Authorization: `Bearer ${token}` },
    data: { name },
  });
  if (!workspace.ok()) {
    throw new Error(
      `workspace creation failed with ${workspace.status()}: ${await workspace.text()}`,
    );
  }
  return workspace.json();
}

export async function assignBuiltInTheme(
  request: APIRequestContext,
  token: string,
  workspaceID: string,
  themeID: string,
): Promise<void> {
  const headers = { Authorization: `Bearer ${token}` };
  // The built-in catalogue is longer than one page, so follow the cursor.
  type Reference = { kind: string; id: string; version: number };
  let reference: Reference | undefined;
  let cursor: string | undefined;
  do {
    const available = await request.get("/api/v1/themes/available", {
      headers,
      params: { workspace_id: workspaceID, limit: 100, ...(cursor ? { cursor } : {}) },
    });
    if (!available.ok()) {
      throw new Error(
        `available themes failed with ${available.status()}: ${await available.text()}`,
      );
    }
    const catalog = (await available.json()) as {
      items: Array<{ reference: Reference }>;
      next_cursor?: string;
    };
    reference = catalog.items.find(
      (item) => item.reference.kind === "built_in" && item.reference.id === themeID,
    )?.reference;
    cursor = catalog.next_cursor || undefined;
  } while (!reference && cursor);
  if (!reference) {
    throw new Error(`built-in theme ${JSON.stringify(themeID)} is not available`);
  }

  const assignment = await request.put(`/api/v1/theme-assignments/${workspaceID}`, {
    headers,
    data: { reference },
  });
  if (!assignment.ok()) {
    throw new Error(
      `theme assignment failed with ${assignment.status()}: ${await assignment.text()}`,
    );
  }
}

type PublicationOptions = {
  contentProfile?: string;
  mediaIDs?: string[];
} & Partial<
  Pick<
    components["schemas"]["CreatePublicationBody"],
    "title" | "segments" | "renditions" | "social_account_ids" | "intent" | "creation_preset"
  >
>;

export async function createPublication(
  request: APIRequestContext,
  token: string,
  workspaceID: string,
  sourceText: string,
  { contentProfile = "short_text", mediaIDs = [], ...fields }: PublicationOptions = {},
) {
  const publication = await request.post("/api/v1/publications", {
    headers: { Authorization: `Bearer ${token}` },
    data: {
      workspace_id: workspaceID,
      title: sourceText.slice(0, 80) || "Untitled",
      content_profile: contentProfile,
      source_text: sourceText,
      social_account_ids: [],
      media: mediaIDs.map((mediaID) => ({ media_id: mediaID })),
      ...fields,
    },
  });
  if (!publication.ok()) {
    throw new Error(
      `publication creation failed with ${publication.status()}: ${await publication.text()}`,
    );
  }
  return publication.json() as Promise<{
    id: string;
    publication_id?: string;
    revision: number;
    source_text: string;
  }>;
}

/**
 * Makes the page read as the hosted service. A hosted server says so in a
 * `<meta>` tag of the app shell; the test server is self-hosted and does not.
 */
export async function markHostedEdition(page: Page): Promise<void> {
  await page.addInitScript(() => {
    const meta = document.createElement("meta");
    meta.name = "openpost-edition";
    meta.content = "cloud";
    const place = () => {
      if (!document.head) return false;
      document.head.append(meta);
      return true;
    };
    if (place()) return;
    const observer = new MutationObserver(() => {
      if (place()) observer.disconnect();
    });
    observer.observe(document, { childList: true, subtree: true });
  });
}

type DeploymentFeatures = Partial<
  Pick<
    components["schemas"]["WorkspaceResponse"],
    "client_reviews_enabled" | "short_links_enabled" | "paid_plans_enabled"
  >
>;

/**
 * Makes the app read this server as one with, or without, the named parts. The
 * suites share one server that has client reviews, link domains and an AI key,
 * and no payment provider.
 */
export async function setDeploymentFeatures(page: Page, features: DeploymentFeatures) {
  await page.route(
    (url) => ["/api/v1/app/bootstrap", "/api/v1/workspaces"].includes(url.pathname),
    async (route) => {
      if (route.request().method() !== "GET") return route.fallback();
      const response = await route.fetch();
      if (!response.ok()) return route.fulfill({ response });
      const body = await response.json();
      const workspaces = Array.isArray(body) ? body : (body.workspaces ?? body.items);
      for (const workspace of workspaces) Object.assign(workspace, features);
      await route.fulfill({ response, json: body });
    },
  );
}

/** Makes the app read this server as one with, or without, any AI provider. */
export async function setDeploymentAI(page: Page, available: boolean) {
  const answers: Record<string, unknown> = {
    "/api/v1/publication-builds/config": {
      available,
      decisions_available: available,
      image_captions_available: available,
    },
    "/api/v1/memes/templates": { ai_configured: available },
    "/api/v1/image-generations/config": { available },
    "/api/v1/editor-agent/assistant/status": available
      ? { available: true }
      : { available: false, reason: "not_configured" },
  };
  await page.route(
    (url) => url.pathname in answers,
    async (route) => {
      const response = await route.fetch();
      const body = response.ok() ? await response.json() : {};
      Object.assign(body, answers[new URL(route.request().url()).pathname]);
      if (!available) delete body.model;
      await route.fulfill({ status: 200, json: body });
    },
  );
}

export async function authenticatePage(
  page: Page,
  token: string,
  // Suites cover every destination and the full editor; only the tests of the
  // short navigation and of the simple publish page start where people do.
  options: { interfaceMode: "simple" | "full" } = { interfaceMode: "full" },
) {
  if (options.interfaceMode === "full") {
    // The publish page opens in its simple layout. These suites drive the full
    // editor behind it, so they follow its "Open the full editor" link on sight.
    // The link is pressed in the page because a dialog that opened with the
    // composer may cover it.
    await page.addLocatorHandler(page.getByTestId("simple-composer-open-full"), (link) =>
      link.evaluate((element: HTMLElement) => element.click()),
    );
  }
  await Promise.all([
    options.interfaceMode === "full"
      ? page.addInitScript(() => localStorage.setItem("postcc-interface-mode", "full"))
      : Promise.resolve(),
    page.context().addCookies([
      {
        name: "openpost_session",
        value: token,
        domain: "127.0.0.1",
        path: "/",
        httpOnly: true,
        sameSite: "Lax",
      },
    ]),
    // Most suites exercise the composer at `/`. Posts entry has its own coverage.
    page.addInitScript(() => localStorage.setItem("openpost-landing", "compose")),
  ]);
}

export function composerDestinations(page: Page) {
  return page.getByRole("region", { name: "Destinations", exact: true });
}

export async function clickComposerDeliveryAction(page: Page, name: string) {
  const trigger = page.getByTestId("composer-delivery-menu");
  await expect(trigger).toBeVisible();
  if ((await trigger.getAttribute("aria-expanded")) !== "true") {
    await trigger.click();
  }
  await expect(trigger).toHaveAttribute("aria-expanded", "true");
  const menu = page.getByRole("menu");
  await expect(menu).toBeVisible();
  const action = menu.getByRole("menuitem", { name, exact: true });
  await expect(action).toBeVisible();
  await action.click();
}

export async function openComposerPlatformSettings(page: Page): Promise<void> {
  const toolbar = page.getByTestId("composer-variant-toolbar");
  // With nothing else to offer, the toolbar shows Platform settings as a plain button.
  const menu = toolbar.getByRole("button", { name: "Variant options", exact: true });
  if (await menu.isVisible()) {
    await menu.click();
    await page.getByRole("menuitem", { name: "Platform settings", exact: true }).click();
  } else {
    await toolbar.getByRole("button", { name: "Platform settings", exact: true }).click();
  }
}

/** The open design's or project's name: the first menu of the editor menubar. */
export function editorDocumentMenu(page: Page): Locator {
  return page.getByRole("banner").locator("[data-document-menu]");
}

export async function renameDocument(page: Page, name: string): Promise<void> {
  await editorDocumentMenu(page).dblclick();
  const field = page.getByRole("banner").getByRole("textbox");
  await field.fill(name);
  await field.press("Enter");
  await expect(editorDocumentMenu(page)).toContainText(name);
}

/** Registers `email` and adds them to the workspace with `role` through an accepted invitation. */
export async function addWorkspaceMember(
  request: APIRequestContext,
  ownerToken: string,
  workspaceID: string,
  email: string,
  role: "admin" | "editor" | "approver" | "viewer",
) {
  const member = await registerUser(request, email);
  const invitation = await request.post(`/api/v1/workspaces/${workspaceID}/invitations`, {
    headers: { Authorization: `Bearer ${ownerToken}` },
    data: { email, role },
  });
  if (!invitation.ok()) {
    throw new Error(`invitation failed with ${invitation.status()}: ${await invitation.text()}`);
  }
  const token = new URL((await invitation.json()).accept_url).searchParams.get("token");
  const accepted = await request.post("/api/v1/workspace-invitations/accept", {
    headers: { Authorization: `Bearer ${member.token}` },
    data: { token },
  });
  if (!accepted.ok()) {
    throw new Error(`invitation accept failed with ${accepted.status()}: ${await accepted.text()}`);
  }
  const team = await request.get(`/api/v1/workspaces/${workspaceID}/team`, {
    headers: { Authorization: `Bearer ${ownerToken}` },
  });
  const members = ((await team.json()).members ?? []) as Array<{ user_id: string; email: string }>;
  const userID = members.find((item) => item.email === email)?.user_id;
  if (!userID) throw new Error(`${email} is not on the workspace team`);
  return { token: member.token, userID };
}
