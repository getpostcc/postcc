// A local stand-in for Paddle, for walking PostCC's billing on a development
// instance without a Paddle account. It answers the API calls the server makes,
// sends the webhooks, and serves a payment form in place of Paddle's.
//
//   bun scripts/postcc/paddle-standin.ts <port> <app url> <webhook secret>
//
// Point the instance at it with OPENPOST_PADDLE_API_BASE_URL=http://127.0.0.1:<port>,
// OPENPOST_PADDLE_ENVIRONMENT=sandbox, a key starting with pdl_sdbx_, a client
// token starting with test_, and the same OPENPOST_PADDLE_WEBHOOK_SECRET. The
// browser loads Paddle's script from cdn.paddle.com; a browser test answers that
// address with GET /paddle.js from here, which draws a form that pays here.
//
// It starts with the prices of the plan catalogue. With PADDLE_STANDIN_EMPTY=1
// it starts empty, to run scripts/postcc/paddle-catalog.mjs against.
//
// Controls, all POST with JSON:
//   /__pay     {transaction_id, email?, decline?, webhook?, late?}
//              the customer completes the payment form; late pays an order that
//              was canceled while the payment was on its way
//   /__renew   {subscription_id, fail?}
//              the trial or the period is over: the card is charged, or refuses
//   /__set     {subscription_id, status?, ends_in_days?, decline_next_update?}
//              any other change; canceled ends the subscription now
//   /__refund  {transaction_id, approve?}
//              a refund made in Paddle's dashboard, or the approval of one
//   GET /__state shows everything
//
// A change of plan is prorated by the day here, which is close to Paddle's
// arithmetic and not the same.
import { createHash, createHmac } from "node:crypto";
import { catalogPrices, catalogProducts, readCatalog } from "./paddle-catalog.mjs";

const [portArgument, appArgument, secret] = process.argv.slice(2);
if (!portArgument || !appArgument || !secret) {
  console.error("usage: bun scripts/postcc/paddle-standin.ts <port> <app url> <webhook secret>");
  process.exit(2);
}
const port = Number(portArgument);
const app = appArgument.replace(/\/+$/u, "");
const origin = `http://127.0.0.1:${port}`;
const meta = { request_id: "req_standin" };
const DAY = 86_400_000;

type Json = Record<string, any>;

const stores: Record<string, Map<string, Json>> = {
  products: new Map(),
  prices: new Map(),
  transactions: new Map(),
  subscriptions: new Map(),
  customers: new Map(),
  "notification-settings": new Map(),
  "client-tokens": new Map(),
};
const PREFIX: Record<string, string> = {
  products: "pro",
  prices: "pri",
  transactions: "txn",
  "notification-settings": "ntfset",
  "client-tokens": "ctkn",
};
const declining = new Set<string>();

// IDs and event IDs must not repeat after a restart: the server acts once on each.
const run = Date.now().toString(36);
let counter = 0;
const nextID = (prefix: string) => `${prefix}_${run}${String(++counter).padStart(4, "0")}`;
const stable = (value: string) => createHash("sha1").update(value).digest("hex").slice(0, 12);
const iso = (time = Date.now()) => new Date(time).toISOString();

function create(kind: string, body: Json) {
  const record = { id: nextID(PREFIX[kind]), status: "active", ...body, created_at: iso() };
  stores[kind].set(record.id, record);
  return record;
}

if (!process.env.PADDLE_STANDIN_EMPTY) {
  const catalog = await readCatalog();
  const productIDs: Record<string, string> = {};
  for (const { planID, body } of catalogProducts(catalog))
    productIDs[planID] = create("products", body).id;
  for (const { key, planID, body } of catalogPrices(catalog)) {
    const id = `pri_${key.replaceAll(":", "_")}`;
    stores.prices.set(id, { id, status: "active", ...body, product_id: productIDs[planID] });
  }
}

// Signs and delivers one event the way Paddle does: "ts=<seconds>;h1=<hmac of ts:body>".
async function deliver(eventType: string, data: Json) {
  const body = JSON.stringify({
    event_id: nextID("evt"),
    event_type: eventType,
    occurred_at: iso(),
    data,
  });
  const timestamp = Math.floor(Date.now() / 1000).toString();
  const signature = createHmac("sha256", secret).update(`${timestamp}:${body}`).digest("hex");
  const response = await fetch(`${app}/api/v1/billing/paddle/webhook`, {
    method: "POST",
    headers: {
      "content-type": "application/json",
      "paddle-signature": `ts=${timestamp};h1=${signature}`,
    },
    body,
  }).catch((error: Error) => error);
  if (response instanceof Error) {
    console.error(`webhook ${eventType} was not delivered: ${response.message}`);
    return { event: eventType, status: 0 };
  }
  return { event: eventType, status: response.status };
}

const answer = (data: unknown, status = 200) => Response.json({ data, meta }, { status });
const refusal = (code: string, detail: string, status = 400) =>
  Response.json({ error: { type: "request_error", code, detail }, meta }, { status });
const notFound = () => refusal("not_found", "not found", 404);

const amountOf = (price: Json) => Number(price.unit_price.amount);
const monthsOf = (price: Json) => (price.billing_cycle?.interval === "year" ? 12 : 1);
const priceOf = (subscription: Json) => subscription.items[0].price as Json;

function periodAfter(start: number, price: Json) {
  const end = new Date(start);
  end.setUTCMonth(end.getUTCMonth() + monthsOf(price));
  return { starts_at: iso(start), ends_at: iso(end.getTime()) };
}

function totals(amount: number) {
  const money = String(amount);
  // Paddle keeps 5% and 50 cents. No tax here: it depends on where people live.
  const fee = amount > 0 ? String(Math.round(amount * 0.05) + 50) : "0";
  return {
    subtotal: money,
    discount: "0",
    tax: "0",
    total: money,
    credit: "0",
    balance: "0",
    grand_total: money,
    grand_total_tax: "0",
    fee,
    earnings: String(amount - Number(fee)),
    currency_code: "USD",
  };
}

const item = (price: Json) => ({ status: "active", quantity: 1, recurring: true, price });

function touch(subscription: Json) {
  const last = Date.parse(subscription.updated_at ?? 0);
  subscription.updated_at = iso(Math.max(Date.now(), last + 1));
}

/** The payment form was completed: a customer, a subscription and its webhooks. */
async function pay(input: Json) {
  const transaction = stores.transactions.get(String(input.transaction_id));
  if (!transaction) return notFound();
  if (transaction.status === "completed" || (transaction.status === "canceled" && !input.late))
    return refusal("transaction_immutable", `this is ${transaction.status} already`);
  if (input.decline) return refusal("transaction_payment_declined", "the card was declined");
  const email = String(input.email || transaction.email || "customer@example.test");
  const customer = {
    id: `ctm_${stable(email)}`,
    email,
    name: "Stand-in customer",
    status: "active",
  };
  stores.customers.set(customer.id, customer);
  const price = transaction.items[0].price as Json;
  const now = Date.now();
  const trial = price.trial_period;
  const period = trial
    ? { starts_at: iso(now), ends_at: iso(now + trial.frequency * DAY) }
    : periodAfter(now, price);
  const subscription: Json = {
    id: `sub_${stable(transaction.id)}`,
    status: trial ? "trialing" : "active",
    customer_id: customer.id,
    currency_code: "USD",
    created_at: iso(now),
    updated_at: iso(now),
    started_at: iso(now),
    first_billed_at: trial ? null : iso(now),
    next_billed_at: period.ends_at,
    canceled_at: null,
    paused_at: null,
    current_billing_period: period,
    scheduled_change: null,
    custom_data: transaction.custom_data,
    items: [item(price)],
  };
  stores.subscriptions.set(subscription.id, subscription);
  Object.assign(transaction, {
    status: "completed",
    customer_id: customer.id,
    subscription_id: subscription.id,
    billed_at: iso(now),
    updated_at: iso(now),
    details: { totals: totals(trial ? 0 : amountOf(price)), line_items: [] },
  });
  const webhooks =
    input.webhook === false
      ? []
      : [
          await deliver("subscription.created", subscription),
          await deliver("transaction.completed", transaction),
        ];
  return Response.json({
    subscription_id: subscription.id,
    transaction_id: transaction.id,
    webhooks,
  });
}

/** The trial or the paid period is over. */
async function renew(input: Json) {
  const subscription = stores.subscriptions.get(String(input.subscription_id));
  if (!subscription) return notFound();
  touch(subscription);
  if (subscription.scheduled_change) return end(subscription);
  if (input.fail) {
    subscription.status = "past_due";
    return Response.json({ webhooks: [await deliver("subscription.past_due", subscription)] });
  }
  const price = priceOf(subscription);
  const period = periodAfter(Date.now(), price);
  Object.assign(subscription, {
    status: "active",
    current_billing_period: period,
    next_billed_at: period.ends_at,
    first_billed_at: subscription.first_billed_at ?? period.starts_at,
  });
  const transaction = charge(subscription, amountOf(price));
  return Response.json({
    transaction_id: transaction.id,
    webhooks: [
      await deliver("subscription.updated", subscription),
      await deliver("transaction.completed", transaction),
    ],
  });
}

function charge(subscription: Json, amount: number) {
  return create("transactions", {
    status: "completed",
    customer_id: subscription.customer_id,
    subscription_id: subscription.id,
    custom_data: subscription.custom_data,
    currency_code: "USD",
    items: [{ price: priceOf(subscription), quantity: 1 }],
    billed_at: iso(),
    updated_at: iso(),
    details: { totals: totals(amount), line_items: [] },
  });
}

async function end(subscription: Json) {
  touch(subscription);
  Object.assign(subscription, {
    status: "canceled",
    canceled_at: subscription.updated_at,
    scheduled_change: null,
    next_billed_at: null,
    current_billing_period: null,
  });
  return Response.json({ webhooks: [await deliver("subscription.canceled", subscription)] });
}

async function set(input: Json) {
  const subscription = stores.subscriptions.get(String(input.subscription_id));
  if (!subscription) return notFound();
  if (input.decline_next_update) {
    declining.add(subscription.id);
    return Response.json({ decline_next_update: true });
  }
  if (input.status === "canceled") return end(subscription);
  if (input.status) subscription.status = String(input.status);
  if (input.ends_in_days !== undefined) moveEnd(subscription, input.ends_in_days);
  touch(subscription);
  return Response.json({ webhooks: [await deliver("subscription.updated", subscription)] });
}

function moveEnd(subscription: Json, inDays: number) {
  const endsAt = iso(Date.now() + inDays * DAY);
  subscription.next_billed_at = endsAt;
  subscription.current_billing_period = {
    ...subscription.current_billing_period,
    ends_at: endsAt,
  };
}

const adjustments = new Map<string, Json>();

/** A refund waits until it is approved, as most do on a live account. */
async function refund(transactionID: string, approve: boolean) {
  const transaction = stores.transactions.get(transactionID);
  if (!transaction?.details) return notFound();
  const paid = transaction.details.totals as Json;
  let adjustment = [...adjustments.values()].find((one) => one.transaction_id === transactionID);
  const created = !adjustment;
  adjustment ??= {
    id: nextID("adj"),
    action: "refund",
    type: "full",
    transaction_id: transactionID,
    subscription_id: transaction.subscription_id,
    customer_id: transaction.customer_id,
    currency_code: "USD",
    status: "pending_approval",
    reason: "",
    totals: {
      subtotal: paid.subtotal,
      tax: paid.tax,
      total: paid.total,
      fee: paid.fee,
      retained_fee: paid.fee,
      earnings: paid.earnings,
      currency_code: "USD",
    },
    created_at: iso(),
  };
  adjustments.set(adjustment.id, adjustment);
  const webhooks = created ? [await deliver("adjustment.created", adjustment)] : [];
  if (approve) {
    adjustment.status = "approved";
    webhooks.push(await deliver("adjustment.updated", adjustment));
  }
  return { adjustment, webhooks };
}

// A change of plan as Paddle's prorated_immediately does it: the unused part of
// the old price is credited, the new price is charged for the rest of the
// period, or in full for a new period when the billing interval changes.
function prorate(subscription: Json, next: Json) {
  const from = priceOf(subscription);
  const period = subscription.current_billing_period as Json;
  const starts = Date.parse(period.starts_at);
  const ends = Date.parse(period.ends_at);
  const left = Math.min(1, Math.max(0, (ends - Date.now()) / (ends - starts)));
  const sameInterval = monthsOf(from) === monthsOf(next);
  return {
    credit: Math.round(amountOf(from) * left),
    charge: sameInterval ? Math.round(amountOf(next) * left) : amountOf(next),
    period: sameInterval ? period : periodAfter(Date.now(), next),
  };
}

async function update(subscription: Json, input: Json, preview: boolean) {
  if (subscription.status === "canceled")
    return refusal("subscription_update_when_canceled", "the subscription has ended");
  if (input.scheduled_change === null && !preview) {
    subscription.scheduled_change = null;
    touch(subscription);
    void deliver("subscription.updated", subscription);
    return answer(subscription);
  }
  if (subscription.scheduled_change)
    return refusal("subscription_locked_pending_changes", "a change is already scheduled", 409);
  if (input.next_billed_at) {
    if (Date.parse(input.next_billed_at) < Date.now() + 1_800_000)
      return refusal("subscription_next_billed_at_too_soon", "less than 30 minutes ahead");
    subscription.next_billed_at = input.next_billed_at;
    subscription.current_billing_period.ends_at = input.next_billed_at;
    touch(subscription);
    void deliver("subscription.updated", subscription);
    return answer(subscription);
  }
  return changePrice(subscription, input, preview);
}

function changePrice(subscription: Json, input: Json, preview: boolean) {
  const price = stores.prices.get(String(input.items?.[0]?.price_id));
  if (!price || price.status !== "active")
    return refusal("subscription_new_items_not_valid", "no such active price");
  if (subscription.status === "past_due")
    return refusal("subscription_update_when_past_due", "the subscription is past due");
  const trialing = subscription.status === "trialing";
  if (trialing !== (input.proration_billing_mode === "do_not_bill"))
    return refusal(
      "subscription_update_when_trialing",
      "a trial takes do_not_bill, a paid period prorated_immediately",
    );
  const result = trialing
    ? { credit: 0, charge: 0, period: subscription.current_billing_period as Json }
    : prorate(subscription, price);
  const net = result.charge - result.credit;
  if (preview) {
    const money = (amount: number) => ({ amount: String(amount), currency_code: "USD" });
    return answer({
      ...subscription,
      items: [item(price)],
      current_billing_period: result.period,
      next_billed_at: result.period.ends_at,
      recurring_transaction_details: { totals: totals(amountOf(price)) },
      update_summary: trialing
        ? null
        : {
            credit: money(result.credit),
            charge: money(result.charge),
            result: { action: net < 0 ? "credit" : "charge", ...money(Math.abs(net)) },
          },
    });
  }
  if (declining.delete(subscription.id))
    return refusal("subscription_payment_declined", "the payment was declined");
  Object.assign(subscription, {
    items: [item(price)],
    current_billing_period: result.period,
    next_billed_at: result.period.ends_at,
  });
  touch(subscription);
  // Paddle answers with the changed subscription and reports it by webhook too.
  void deliver("subscription.updated", subscription);
  if (net > 0) void deliver("transaction.completed", charge(subscription, net));
  return answer(subscription);
}

function cancel(subscription: Json, input: Json) {
  if (subscription.status === "canceled")
    return refusal("subscription_is_canceled_action_invalid", "the subscription has ended");
  if (input.effective_from === "immediately") {
    void end(subscription);
  } else {
    subscription.scheduled_change = {
      action: "cancel",
      effective_at: subscription.current_billing_period.ends_at,
      resume_at: null,
    };
    touch(subscription);
    void deliver("subscription.updated", subscription);
  }
  return answer(subscription);
}

function readSubscription(subscription: Json, include: string | null) {
  if (!include?.includes("next_transaction") || !subscription.next_billed_at)
    return answer(subscription);
  const amount = amountOf(priceOf(subscription));
  return answer({
    ...subscription,
    next_transaction: {
      billing_period: {},
      details: { totals: totals(amount), line_items: [] },
      adjustments: [],
    },
  });
}

function portal(customerID: string, input: Json) {
  const links = ((input.subscription_ids ?? []) as string[]).map((id) => ({
    id,
    cancel_subscription: `${origin}/portal/${id}/cancel`,
    update_subscription_payment_method: `${origin}/portal/${id}/payment`,
  }));
  return answer(
    {
      id: nextID("cpls"),
      customer_id: customerID,
      urls: { general: { overview: `${origin}/portal/${customerID}` }, subscriptions: links },
      created_at: iso(),
    },
    201,
  );
}

function openTransaction(input: Json) {
  const price = stores.prices.get(String(input.items?.[0]?.price_id));
  if (!price || price.status !== "active")
    return refusal("transaction_price_not_found", "no such active price");
  return answer(
    create("transactions", {
      status: "draft",
      custom_data: input.custom_data ?? {},
      currency_code: "USD",
      items: [{ price, quantity: 1 }],
      details: { totals: totals(price.trial_period ? 0 : amountOf(price)), line_items: [] },
    }),
    201,
  );
}

/** Paddle cancels an order until it is paid, and never one that a subscription made. */
function changeTransaction(transaction: Json, input: Json) {
  if (input.status !== "canceled" || !["draft", "ready"].includes(transaction.status))
    return refusal(
      "transaction_invalid_status_change",
      `Invalid attempt to change status from '${transaction.status}' to '${input.status}'.`,
    );
  Object.assign(transaction, { status: "canceled", updated_at: iso() });
  return answer(transaction);
}

function listTransactions(query: URLSearchParams) {
  const only = (name: string, value: unknown) =>
    !query.has(name) || query.get(name)!.split(",").includes(String(value));
  const data = [...stores.transactions.values()]
    .filter((one) => only("subscription_id", one.subscription_id) && only("status", one.status))
    .map((one) => ({
      ...one,
      adjustments: [...adjustments.values()].filter((made) => made.transaction_id === one.id),
    }));
  return Response.json({
    data,
    meta: { ...meta, pagination: { per_page: 30, has_more: false, estimated_total: data.length } },
  });
}

/** Products, prices, webhooks and browser tokens: what the catalogue script sets up. */
function manage(kind: string, id: string | undefined, method: string, input: Json) {
  const store = stores[kind];
  if (method === "GET" && !id)
    return Response.json({
      data: [...store.values()].filter((record) => record.status === "active"),
      meta: { ...meta, pagination: { per_page: 200, has_more: false } },
    });
  const extra: Json = {};
  if (kind === "notification-settings") {
    if (input.subscribed_events)
      extra.subscribed_events = input.subscribed_events.map((name: string) => ({ name }));
    if (method === "POST") Object.assign(extra, { active: true, endpoint_secret_key: secret });
  }
  if (kind === "client-tokens" && method === "POST") extra.token = "test_standin";
  if (method === "POST" && !id) return answer(create(kind, { ...input, ...extra }), 201);
  const record = id && store.get(id);
  if (!record) return notFound();
  if (method === "PATCH") Object.assign(record, input, extra);
  return answer(record);
}

// Paddle's script, as much of it as the app uses: it draws a form into the
// frame target and pays here. Nothing typed into it is sent anywhere else.
const SCRIPT = `(() => {
  const listeners = [];
  const emit = (event) => listeners.forEach((listener) => listener(event));
  const form = (target, options) => {
    target.innerHTML = "";
    const node = document.createElement("form");
    node.dataset.testid = "paddle-standin";
    node.style.cssText = "display:grid;gap:10px;font:14px system-ui;padding:4px 0";
    node.innerHTML =
      '<label>Email<br><input name="email" type="email" style="width:100%;padding:9px;border:1px solid #cbd5e1;border-radius:8px"></label>' +
      '<label>Card number<br><input name="card" value="4242 4242 4242 4242" style="width:100%;padding:9px;border:1px solid #cbd5e1;border-radius:8px"></label>' +
      '<label><input type="checkbox" name="decline"> the card refuses</label>' +
      '<p role="alert" style="color:#b91c1c;margin:0"></p>' +
      '<button style="padding:11px;border:0;border-radius:8px;background:#0f172a;color:#fff">Pay with the stand-in</button>';
    node.elements.email.value = options.customer?.email ?? "";
    node.addEventListener("submit", async (event) => {
      event.preventDefault();
      const answer = await fetch("${origin}/__pay", {
        method: "POST",
        body: JSON.stringify({
          transaction_id: options.transactionId,
          email: node.elements.email.value,
          decline: node.elements.decline.checked,
          webhook: window.__paddleStandinWebhook !== false,
          late: window.__paddleStandinLate === true,
        }),
      });
      if (!answer.ok) {
        node.querySelector("p").textContent = "The card was declined.";
        emit({ name: "checkout.payment.failed", data: { transaction_id: options.transactionId } });
        return;
      }
      emit({ name: "checkout.completed", data: { transaction_id: options.transactionId, status: "completed" } });
    });
    target.append(node);
    emit({ name: "checkout.loaded", data: { transaction_id: options.transactionId } });
  };
  window.Paddle = window.PaddleBillingV1 = {
    Initialized: false,
    Environment: { set() {} },
    Initialize({ eventCallback }) {
      this.Initialized = true;
      if (eventCallback) listeners.push(eventCallback);
    },
    Update({ eventCallback }) { if (eventCallback) { listeners.length = 0; listeners.push(eventCallback); } },
    Checkout: {
      open(options) {
        const name = options.settings?.frameTarget;
        const target = (name && document.getElementsByClassName(name)[0]) || document.body.appendChild(document.createElement("div"));
        form(target, options);
      },
      close() { document.querySelector("[data-testid=paddle-standin]")?.remove(); },
    },
  };
})();`;

const crossOrigin = { "access-control-allow-origin": "*", "access-control-allow-headers": "*" };

async function control(pathname: string, input: Json) {
  switch (pathname) {
    case "/__pay":
      return pay(input);
    case "/__renew":
      return renew(input);
    case "/__set":
      return set(input);
    case "/__refund": {
      const result = await refund(String(input.transaction_id), input.approve !== false);
      return result instanceof Response ? result : Response.json(result);
    }
    default:
      return notFound();
  }
}

async function route(request: Request): Promise<Response> {
  const { pathname, searchParams } = new URL(request.url);
  const { method } = request;
  if (method === "OPTIONS") return new Response(null, { headers: crossOrigin });
  if (pathname === "/paddle.js")
    return new Response(SCRIPT, { headers: { "content-type": "text/javascript" } });
  if (pathname === "/__state")
    return Response.json({
      ...Object.fromEntries(
        Object.entries(stores).map(([kind, store]) => [kind, [...store.values()]]),
      ),
      adjustments: [...adjustments.values()],
    });
  if (pathname.startsWith("/portal/")) return new Response("Paddle's customer page would be here.");
  const text = method === "GET" ? "" : await request.text();
  const input = (text ? JSON.parse(text) : {}) as Json;
  if (pathname.startsWith("/__")) {
    const response = await control(pathname, input);
    for (const [name, value] of Object.entries(crossOrigin)) response.headers.set(name, value);
    return response;
  }
  if (!request.headers.get("authorization")?.startsWith("Bearer pdl_"))
    return refusal("authentication_missing", "no API key", 401);
  const [, kind, id, action] = pathname.split("/");
  if (["products", "prices", "notification-settings", "client-tokens"].includes(kind))
    return manage(kind, id, method, input);
  if (kind === "adjustments" && method === "POST") {
    const result = await refund(String(input.transaction_id), false);
    return result instanceof Response ? result : answer(result.adjustment, 201);
  }
  if (kind === "transactions" && !id)
    return method === "POST" ? openTransaction(input) : listTransactions(searchParams);
  const record = id ? stores[kind]?.get(id) : undefined;
  if (!record) return notFound();
  if (kind === "customers" && action === "portal-sessions") return portal(id, input);
  if (kind === "transactions" && method === "PATCH") return changeTransaction(record, input);
  if (kind !== "subscriptions") return answer(record);
  if (method === "PATCH") return update(record, input, action === "preview");
  if (action === "cancel") return cancel(record, input);
  return readSubscription(record, searchParams.get("include"));
}

Bun.serve({
  hostname: "127.0.0.1",
  port,
  async fetch(request) {
    console.error(`${request.method} ${new URL(request.url).pathname}`);
    return route(request);
  },
});
console.error(`Paddle stand-in on ${origin}, delivering webhooks to ${app}`);
