#!/usr/bin/env bun
// Sets a Paddle account up for selling PostCC's plans: a product for each plan,
// its prices by the month and by the year, with the free trial and without, the
// webhook and the browser token. Everything comes from
// packages/plan-catalog/src/catalog.json, and the server compares each price
// with that file before it sells it.
//
//   OPENPOST_PADDLE_API_KEY=... OPENPOST_PADDLE_ENVIRONMENT=sandbox \
//     bun scripts/postcc/paddle-catalog.mjs --app https://app.getpostcc.com \
//       --out <file for the settings>
//
// Run it again after a price changed: it keeps what matches, adds the new price
// and archives the old one. People who already pay keep the price they have.
// --check changes nothing and says what a run would do. The file named by --out
// receives the server's settings; nothing secret is printed.
//
// How the account is brought in line follows another version of OpenPost, named
// in NOTICE.md.
import { chmod, mkdir, readFile, writeFile } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { parseArgs } from "node:util";

const ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../..");
const CATALOG = path.join(ROOT, "packages/plan-catalog/src/catalog.json");
const API = { sandbox: "https://sandbox-api.paddle.com", production: "https://api.paddle.com" };

/** The custom data that marks what is ours. The server reads the second one. */
export const PLAN_FIELD = "postcc_plan";
export const PRICE_FIELD = "postcc_price";

/** What the server acts on (apps/server/internal/services/billing/paddle_events.go). */
export const EVENTS = [
  "customer.created",
  "customer.updated",
  "subscription.activated",
  "subscription.canceled",
  "subscription.created",
  "subscription.past_due",
  "subscription.paused",
  "subscription.resumed",
  "subscription.trialing",
  "subscription.updated",
  "transaction.completed",
  "adjustment.created",
  "adjustment.updated",
];

export async function readCatalog() {
  return JSON.parse(await readFile(CATALOG, "utf8"));
}

/** A product for each plan. Its name is on the customer's invoice and card statement. */
export function catalogProducts(catalog) {
  return catalog.plans.map((plan) => ({
    planID: plan.id,
    body: {
      name: `PostCC ${plan.name}`,
      description: `Plan, schedule and publish videos and posts to ${plan.limits.social_accounts} accounts of your own.`,
      tax_category: "saas",
      custom_data: { [PLAN_FIELD]: plan.id },
    },
  }));
}

/** Every price the server asks Paddle for. */
export function catalogPrices(catalog) {
  const terms = catalog.purchase_terms;
  return catalog.plans.flatMap((plan) =>
    ["monthly", "annual"].flatMap((period) =>
      [false, true].map((trial) => {
        const yearly = period === "annual";
        const key = [plan.id, period, ...(trial ? ["trial"] : [])].join(":");
        return {
          key,
          planID: plan.id,
          body: {
            name: yearly ? "Yearly" : "Monthly",
            description: `PostCC ${plan.name}, billed ${yearly ? "yearly" : "monthly"}${trial ? `, first ${terms.trial_days} days free` : ""}`,
            unit_price: {
              amount: String(plan.monthly_price_usd * (yearly ? terms.yearly_months : 1) * 100),
              currency_code: "USD",
            },
            billing_cycle: { interval: yearly ? "year" : "month", frequency: 1 },
            trial_period: trial
              ? {
                  interval: "day",
                  frequency: terms.trial_days,
                  requires_payment_method: terms.card_required,
                }
              : null,
            quantity: { minimum: 1, maximum: 1 },
            tax_mode: "external",
            custom_data: { [PRICE_FIELD]: key },
          },
        };
      }),
    ),
  );
}

const cycle = (value) => (value ? `${value.frequency} ${value.interval}` : "none");
const trialOf = (value) => `${cycle(value)} ${value?.requires_payment_method ?? ""}`;

function samePrice(existing, body) {
  return (
    existing.name === body.name &&
    existing.unit_price.amount === body.unit_price.amount &&
    existing.unit_price.currency_code === body.unit_price.currency_code &&
    cycle(existing.billing_cycle) === cycle(body.billing_cycle) &&
    trialOf(existing.trial_period) === trialOf(body.trial_period) &&
    existing.quantity?.maximum === body.quantity.maximum &&
    existing.tax_mode === body.tax_mode
  );
}

/**
 * Brings the account in line with the catalogue. `call(method, path, body)`
 * returns Paddle's `data`; `change` is the same for calls that change something,
 * so a dry run can leave them out.
 */
export async function syncCatalog({ call, change = call, catalog, appURL }) {
  const steps = [];
  const products = {};
  const existing = await call("GET", "/products?status=active&per_page=200");
  for (const { planID, body } of catalogProducts(catalog)) {
    const found = existing.find((product) => product.custom_data?.[PLAN_FIELD] === planID);
    if (!found) {
      steps.push(`new product ${body.name}`);
      products[planID] = (await change("POST", "/products", body))?.id;
      continue;
    }
    products[planID] = found.id;
    if (found.name !== body.name || found.description !== body.description) {
      steps.push(`renamed product ${body.name}`);
      await change("PATCH", `/products/${found.id}`, {
        name: body.name,
        description: body.description,
      });
    }
  }

  // An archived price goes on billing the subscriptions that already have it.
  const old = new Map(
    (await call("GET", "/prices?status=active&per_page=200"))
      .filter((price) => price.custom_data?.[PRICE_FIELD])
      .map((price) => [price.id, price]),
  );
  const missing = [];
  for (const price of catalogPrices(catalog)) {
    const kept = [...old.values()].find(
      (candidate) =>
        candidate.custom_data[PRICE_FIELD] === price.key && samePrice(candidate, price.body),
    );
    if (kept) old.delete(kept.id);
    else missing.push(price);
  }
  // The old price goes first: the server refuses to sell while two are active
  // for one key, and never sells the wrong one.
  for (const [id, price] of old) {
    steps.push(`archived price ${price.custom_data[PRICE_FIELD]} (${id})`);
    await change("PATCH", `/prices/${id}`, { status: "archived" });
  }
  for (const { key, planID, body } of missing) {
    steps.push(`new price ${key}: USD ${Number(body.unit_price.amount) / 100}`);
    await change("POST", "/prices", { ...body, product_id: products[planID] });
  }

  const destination = `${appURL}/api/v1/billing/paddle/webhook`;
  const webhooks = await call("GET", "/notification-settings?per_page=200");
  let webhook = webhooks.find((entry) => entry.destination === destination && entry.active);
  if (!webhook) {
    steps.push(`new webhook ${destination}`);
    webhook = await change("POST", "/notification-settings", {
      description: "PostCC plans",
      type: "url",
      destination,
      subscribed_events: EVENTS,
      api_version: 1,
    });
  } else if (
    EVENTS.some((event) => !webhook.subscribed_events.some(({ name }) => name === event))
  ) {
    steps.push("more events for the webhook");
    webhook = await change("PATCH", `/notification-settings/${webhook.id}`, {
      subscribed_events: EVENTS,
    });
  }

  const tokens = await call("GET", "/client-tokens?status=active&per_page=200");
  let token = tokens.find((entry) => entry.name === "PostCC checkout");
  if (!token) {
    steps.push("new browser token");
    token = await change("POST", "/client-tokens", {
      name: "PostCC checkout",
      description: "Opens the payment form in the app",
    });
  }
  return { steps, webhookSecret: webhook?.endpoint_secret_key, clientToken: token?.token };
}

/** Calls Paddle's API and returns `data`, following pages. */
export function paddleCaller(base, apiKey) {
  return async function call(method, target, body) {
    const collected = [];
    let url = `${base}${target}`;
    for (;;) {
      const response = await fetch(url, {
        method,
        headers: {
          authorization: `Bearer ${apiKey}`,
          "content-type": "application/json",
          "paddle-version": "1",
        },
        body: body ? JSON.stringify(body) : undefined,
      });
      const answer = await response.json().catch(() => ({}));
      if (!response.ok) {
        const error = answer.error ?? {};
        throw new Error(
          `Paddle ${method} ${target.split("?")[0]}: ${response.status} ${error.code ?? ""} ${error.detail ?? ""} ${JSON.stringify(error.errors ?? [])}`,
        );
      }
      if (!Array.isArray(answer.data)) return answer.data;
      collected.push(...answer.data);
      if (!answer.meta?.pagination?.has_more) return collected;
      url = answer.meta.pagination.next;
    }
  };
}

async function main() {
  const { values } = parseArgs({
    options: {
      app: { type: "string" },
      out: { type: "string" },
      check: { type: "boolean", default: false },
    },
  });
  const apiKey = process.env.OPENPOST_PADDLE_API_KEY?.trim();
  const environment = process.env.OPENPOST_PADDLE_ENVIRONMENT?.trim();
  if (!apiKey || !API[environment] || !values.app || (!values.out && !values.check)) {
    throw new Error(
      "set OPENPOST_PADDLE_API_KEY and OPENPOST_PADDLE_ENVIRONMENT (sandbox or production), and pass --app <url> and --out <file>, or --check",
    );
  }
  const out = values.out && path.resolve(values.out);
  if (out && !path.relative(ROOT, out).startsWith("..")) {
    throw new Error("--out holds secrets: name a file outside the repository");
  }
  const appURL = new URL(values.app).origin;
  const base = process.env.OPENPOST_PADDLE_API_BASE_URL?.trim() || API[environment];
  const call = paddleCaller(base, apiKey);
  const { steps, webhookSecret, clientToken } = await syncCatalog({
    call,
    change: values.check ? async () => undefined : call,
    catalog: await readCatalog(),
    appURL,
  });
  console.log(steps.length ? steps.join("\n") : "nothing to change");
  if (values.check) return;
  await mkdir(path.dirname(out), { recursive: true });
  await writeFile(
    out,
    `${JSON.stringify(
      {
        OPENPOST_PADDLE_API_KEY: apiKey,
        OPENPOST_PADDLE_ENVIRONMENT: environment,
        OPENPOST_PADDLE_CLIENT_TOKEN: clientToken,
        OPENPOST_PADDLE_WEBHOOK_SECRET: webhookSecret,
      },
      null,
      2,
    )}\n`,
    { mode: 0o600 },
  );
  await chmod(out, 0o600);
  console.log(`settings written to ${out}`);
}

if (import.meta.main) {
  await main().catch((error) => {
    console.error(error.message);
    process.exitCode = 1;
  });
}
