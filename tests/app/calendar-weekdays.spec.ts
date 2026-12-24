import { randomUUID } from "node:crypto";
import { expect, test, type Locator } from "@playwright/test";
import { authenticatePage, createPublication, createWorkspace, registerUser } from "./helpers";
import { execute } from "./database";

/** Every date stands under one name, and the name is that date's own weekday. */
async function expectDatesUnderTheirWeekday(
  calendar: Locator,
  names: string,
  dates: string,
  weekday: (date: Date) => string,
) {
  await expect(calendar.locator(dates).first()).toBeVisible();
  // Names and dates are read at one moment: a window that is still opening moves both.
  const [heads, days] = await calendar.evaluate(
    (element, selectors) =>
      selectors.map((selector) =>
        [...element.querySelectorAll<HTMLElement>(selector)].map((cell) => {
          const { x, width } = cell.getBoundingClientRect();
          const { value, calendarDate, calendarDay } = cell.dataset;
          return {
            text: cell.textContent!.trim(),
            date: value ?? calendarDate ?? calendarDay ?? "",
            middle: x + width / 2,
          };
        }),
      ),
    [names, dates],
  );
  expect(heads).toHaveLength(7);
  expect(days.length % 7).toBe(0);
  for (const [index, day] of days.entries()) {
    const head = heads[index % 7];
    expect(Math.abs(head.middle - day.middle), `${head.text} above ${day.date}`).toBeLessThan(1);
    expect(head.text, day.date).toBe(weekday(new Date(`${day.date}T00:00:00Z`)));
  }
}

// Under the wrong weekday a date gets chosen for the wrong day. The first day of the week is the
// team's own setting, whatever language somebody reads.
for (const { locale, weekStart } of [
  { locale: "en-US", weekStart: 1 },
  { locale: "ja-JP", weekStart: 0 },
]) {
  test.describe(`weekdays in ${locale}, from day ${weekStart}`, () => {
    test.use({ locale });

    test("every calendar shows each date under its own weekday", async ({ page, request }) => {
      const auth = await registerUser(request, `weekdays-${randomUUID()}@example.com`);
      const headers = { Authorization: `Bearer ${auth.token}` };
      const workspace = await createWorkspace(request, auth.token, "Weekdays");
      const settings = await request.patch(`/api/v1/workspaces/${workspace.id}/settings`, {
        headers,
        data: { timezone: "UTC", week_start: weekStart },
      });
      expect(settings.ok()).toBe(true);
      const account = randomUUID();
      execute(
        `INSERT INTO social_accounts (id,workspace_id,slug,platform,account_id,account_username,access_token_encrypted,is_active) VALUES ('${account}','${workspace.id}','weekdays-${account}','bluesky','${account}','studio','\\x00',true);`,
      );
      const post = await createPublication(request, auth.token, workspace.id, "On the right day", {
        social_account_ids: [account],
      });
      execute(
        `UPDATE publications SET status='scheduled', scheduled_at=now() + interval '2 days' WHERE id='${post.id}'; UPDATE renditions SET status='scheduled' WHERE publication_id='${post.id}';`,
      );
      await authenticatePage(page, auth.token, { interfaceMode: "simple" });
      const names = (weekday: "short" | "long") => {
        const format = new Intl.DateTimeFormat(locale, { weekday, timeZone: "UTC" });
        return (date: Date) => format.format(date);
      };

      for (const width of [390, 1440]) {
        await page.setViewportSize({ width, height: 900 });
        // The window that sets the time of a post, a new one or one that is planned already.
        await page.goto(`/publications/${post.id}?workspace_id=${workspace.id}`);
        await page.getByTestId("composer-edit-schedule").click();
        await expectDatesUnderTheirWeekday(
          page.getByTestId("schedule-dialog-shell"),
          "thead th",
          "[data-bits-day]",
          (date) => names("short")(date).slice(0, 2),
        );

        await page.goto("/calendar");
        if (width === 390) {
          await expectDatesUnderTheirWeekday(
            page.getByTestId("calendar-date-picker"),
            ":scope > div:first-of-type > span",
            "[data-calendar-date]",
            names("short"),
          );
        } else {
          await expectDatesUnderTheirWeekday(
            page.locator(".month-shell"),
            ":scope > div:first-of-type > div",
            "[data-calendar-day]",
            names("long"),
          );
        }
      }
    });
  });
}
