import { afterAll, beforeAll, expect, test } from "bun:test";
import path from "node:path";
import { EVENTS, paddleCaller, readCatalog, syncCatalog } from "./paddle-catalog.mjs";

const appURL = "https://app.example.test";
let standin;
let call;

beforeAll(async () => {
  const port = 20_000 + Math.floor(Math.random() * 20_000);
  standin = Bun.spawn(
    ["bun", path.join(import.meta.dir, "paddle-standin.ts"), String(port), appURL, "whsec_test"],
    { env: { ...process.env, PADDLE_STANDIN_EMPTY: "1" }, stdout: "ignore", stderr: "ignore" },
  );
  const base = `http://127.0.0.1:${port}`;
  for (let attempt = 0; attempt < 100; attempt++) {
    if (await fetch(`${base}/__state`).catch(() => null)) break;
    await Bun.sleep(50);
  }
  call = paddleCaller(base, "pdl_sdbx_test");
});

afterAll(() => standin?.kill());

const activePrices = () => call("GET", "/prices?status=active&per_page=200");
const byKey = (prices) => Object.fromEntries(prices.map((p) => [p.custom_data.postcc_price, p]));

test("an empty account gets everything the server asks for, and a second run changes nothing", async () => {
  const catalog = await readCatalog();
  const first = await syncCatalog({ call, catalog, appURL });
  expect(first.steps).toHaveLength(3 + 12 + 2);
  expect(first.webhookSecret).toBe("whsec_test");
  expect(first.clientToken).toBe("test_standin");

  const prices = byKey(await activePrices());
  expect(Object.keys(prices)).toHaveLength(12);
  for (const [key, usd] of Object.entries({
    "founder:monthly": 19,
    "founder:annual": 190,
    "team:monthly": 39,
    "team:annual": 390,
    "agency:monthly": 99,
    "agency:annual": 990,
  })) {
    expect(prices[key].unit_price).toEqual({ amount: String(usd * 100), currency_code: "USD" });
    expect(prices[key].trial_period).toBeNull();
    expect(prices[`${key}:trial`].unit_price.amount).toBe(String(usd * 100));
    expect(prices[`${key}:trial`].trial_period).toEqual({
      interval: "day",
      frequency: 14,
      requires_payment_method: true,
    });
  }
  const [webhook] = await call("GET", "/notification-settings");
  expect(webhook.destination).toBe(`${appURL}/api/v1/billing/paddle/webhook`);
  expect(webhook.subscribed_events.map(({ name }) => name)).toEqual(EVENTS);

  const second = await syncCatalog({ call, catalog, appURL });
  expect(second.steps).toEqual([]);
  expect(second.webhookSecret).toBe("whsec_test");
  expect(byKey(await activePrices())).toEqual(prices);
});

test("a new price replaces the old one, which stays for the people who have it", async () => {
  const catalog = await readCatalog();
  const before = byKey(await activePrices());
  catalog.plans[0].monthly_price_usd = 21;

  const dry = await syncCatalog({ call, change: async () => undefined, catalog, appURL });
  expect(dry.steps).toHaveLength(8);
  expect(byKey(await activePrices())).toEqual(before);

  await syncCatalog({ call, catalog, appURL });
  const after = byKey(await activePrices());
  expect(Object.keys(after)).toHaveLength(12);
  expect(after["founder:monthly"].unit_price.amount).toBe("2100");
  expect(after["founder:annual:trial"].unit_price.amount).toBe("21000");
  expect(after["team:monthly"]).toEqual(before["team:monthly"]);
  const old = await call("GET", `/prices/${before["founder:monthly"].id}`);
  expect(old.status).toBe("archived");
});
