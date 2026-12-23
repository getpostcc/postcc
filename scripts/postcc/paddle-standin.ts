// A local stand-in for the Paddle API and its webhooks, for walking PostCC's
// billing flows on a development instance without a Paddle account.
//
//   bun scripts/postcc/paddle-standin.ts <port> <app url> <webhook secret>
//
// Point the instance at it with OPENPOST_PADDLE_API_BASE_URL=http://127.0.0.1:<port>
// and the same OPENPOST_PADDLE_WEBHOOK_SECRET. It answers the calls the server
// makes (subscription, customer, cancel, portal session, and a change of plan
// with its preview) and has two controls:
//
//   POST /__complete  {attempt_id, email, price_id, status?, days?, started_days_ago?}
//     what Paddle does when a checkout is paid: a subscription and its webhook;
//     started_days_ago puts it part-way through its period, so a change is prorated
//   POST /__set       {subscription_id, status?, price_id?, schedule_cancel?, clear_schedule?,
//                      decline_next_update?, event?}
//     a later change (past_due, canceled, a scheduled cancellation) and its webhook;
//     decline_next_update makes the next change of plan fail as a declined card does
//
// A change of plan is prorated by the day here, which is close to Paddle's
// arithmetic and not the same: it needs the prices' amounts, in cents, as
// PADDLE_STANDIN_PRICES='{"<price id>":{"amount":1900,"months":1},…}' (the
// `pri_…` IDs listed below are known without it). The
// payment form itself is Paddle's and needs a real sandbox account.
import { createHash, createHmac } from "node:crypto";

const [portArgument, appArgument, secret] = process.argv.slice(2);
if (!portArgument || !appArgument || !secret) {
  console.error("usage: bun scripts/postcc/paddle-standin.ts <port> <app url> <webhook secret>");
  process.exit(2);
}
const port = Number(portArgument);
const app = appArgument.replace(/\/+$/u, "");

interface Price {
  amount: number;
  months: number;
  /** An add-on is billed by the unit beside the plan's price. */
  addOn?: boolean;
}

const prices: Record<string, Price> = {
  pri_starter_m: { amount: 1900, months: 1 },
  pri_starter_y: { amount: 18_000, months: 12 },
  pri_pro_m: { amount: 5900, months: 1 },
  pri_pro_y: { amount: 56_400, months: 12 },
  pri_team_m: { amount: 9900, months: 1 },
  pri_team_y: { amount: 94_800, months: 12 },
  pri_addon_account_m: { amount: 400, months: 1, addOn: true },
  pri_addon_account_y: { amount: 3800, months: 12, addOn: true },
  pri_addon_member_m: { amount: 900, months: 1, addOn: true },
  pri_addon_member_y: { amount: 8600, months: 12, addOn: true },
  ...(JSON.parse(process.env.PADDLE_STANDIN_PRICES ?? "{}") as Record<string, Price>),
};

interface Subscription {
  declineNextUpdate?: boolean;
  /** Units of an add-on billed beside the plan. */
  addOn?: { priceID: string; quantity: number } | null;
  checkoutID: string;
  email: string;
  priceID: string;
  status: string;
  updatedAt: string;
  startsAt: string;
  endsAt: string;
  canceledAt: string | null;
  scheduledChange: { action: string; effective_at: string; resume_at: null } | null;
}

const subscriptions = new Map<string, Subscription>();
let events = 0;

const stable = (value: string) => createHash("sha1").update(value).digest("hex").slice(0, 12);
const customerID = (email: string) => `ctm_${stable(email)}`;
const meta = { request_id: "req_standin" };
const origin = `http://127.0.0.1:${port}`;

function present(id: string, record: Subscription) {
  return {
    id,
    status: record.status,
    customer_id: customerID(record.email),
    updated_at: record.updatedAt,
    custom_data: { checkout_id: record.checkoutID },
    current_billing_period: { starts_at: record.startsAt, ends_at: record.endsAt },
    scheduled_change: record.scheduledChange,
    canceled_at: record.canceledAt,
    items: [{ priceID: record.priceID, quantity: 1 }, ...(record.addOn ? [record.addOn] : [])].map(
      (item) => ({
        recurring: true,
        quantity: item.quantity,
        status: "active",
        price: { id: item.priceID, product_id: `pro_${item.priceID}` },
      }),
    ),
  };
}

// The server acts on an event ID once, so IDs must not repeat after a restart.
const run = Date.now().toString(36);

// Signs and delivers one event the way Paddle does: "ts=<seconds>;h1=<hmac of ts:body>".
async function deliver(eventType: string, entityID: string) {
  events += 1;
  const body = JSON.stringify({
    event_id: `evt_${stable(entityID)}${run}${String(events).padStart(4, "0")}`,
    event_type: eventType,
    occurred_at: new Date().toISOString(),
    data: { id: entityID },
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
  });
  return { status: response.status, body: (await response.text()).slice(0, 300) };
}

const notFound = () =>
  Response.json(
    { error: { type: "request_error", code: "not_found", detail: "not found" } },
    { status: 404 },
  );

async function complete(request: Request) {
  const input = (await request.json()) as Record<string, string | number | undefined>;
  const checkoutID = String(input.attempt_id ?? "");
  if (!checkoutID || !input.email || !input.price_id) {
    return Response.json({ error: "attempt_id, email and price_id are required" }, { status: 400 });
  }
  const id = `sub_${stable(checkoutID)}`;
  const now = new Date();
  const started = new Date(now.getTime() - Number(input.started_days_ago ?? 0) * 86_400_000);
  subscriptions.set(id, {
    checkoutID,
    email: String(input.email),
    priceID: String(input.price_id),
    status: String(input.status ?? "active"),
    updatedAt: now.toISOString(),
    startsAt: started.toISOString(),
    endsAt: new Date(now.getTime() + Number(input.days ?? 30) * 86_400_000).toISOString(),
    canceledAt: null,
    scheduledChange: null,
  });
  return Response.json({ subscription_id: id, webhook: await deliver("subscription.created", id) });
}

async function change(request: Request) {
  const input = (await request.json()) as Record<string, string | boolean | undefined>;
  const id = String(input.subscription_id ?? "");
  const record = subscriptions.get(id);
  if (!record) return notFound();
  record.updatedAt = new Date().toISOString();
  if (typeof input.status === "string") record.status = input.status;
  if (typeof input.price_id === "string") record.priceID = input.price_id;
  if (input.schedule_cancel) {
    record.scheduledChange = { action: "cancel", effective_at: record.endsAt, resume_at: null };
  }
  if (input.clear_schedule) record.scheduledChange = null;
  if (input.decline_next_update) {
    record.declineNextUpdate = true;
    return Response.json({ decline_next_update: true });
  }
  if (record.status === "canceled") {
    record.canceledAt = record.updatedAt;
    record.scheduledChange = null;
  }
  const eventType = typeof input.event === "string" ? input.event : "subscription.updated";
  return Response.json({ webhook: await deliver(eventType, id) });
}

const refusal = (code: string, detail: string, status = 400) =>
  Response.json({ error: { type: "request_error", code, detail }, meta }, { status });

// A change of plan as Paddle's prorated_immediately does it: the unused part
// of the old price is credited, the new price is charged for the rest of the
// period, or in full for a new period when the billing interval changes.
interface Billed {
  priceID: string;
  addOn?: { priceID: string; quantity: number } | null;
}

const billedAmount = (billed: Billed) =>
  prices[billed.priceID].amount +
  (billed.addOn ? prices[billed.addOn.priceID].amount * billed.addOn.quantity : 0);

function prorate(record: Subscription, next: Billed, now: Date) {
  const from = { amount: billedAmount(record), months: prices[record.priceID].months };
  const to = { amount: billedAmount(next), months: prices[next.priceID].months };
  const starts = Date.parse(record.startsAt);
  const ends = Date.parse(record.endsAt);
  const left = Math.min(1, Math.max(0, (ends - now.getTime()) / (ends - starts)));
  const sameInterval = from.months === to.months;
  const renewed = new Date(now);
  renewed.setUTCMonth(renewed.getUTCMonth() + to.months);
  const credit = Math.round(from.amount * left);
  const charge = sameInterval ? Math.round(to.amount * left) : to.amount;
  return {
    credit,
    charge,
    startsAt: sameInterval ? record.startsAt : now.toISOString(),
    endsAt: sameInterval ? record.endsAt : renewed.toISOString(),
  };
}

async function update(id: string, record: Subscription, request: Request, preview: boolean) {
  const input = (await request.json()) as { items?: { price_id?: string; quantity?: number }[] };
  const items = (input.items ?? []).map((item) => ({
    priceID: item.price_id ?? "",
    quantity: item.quantity ?? 1,
  }));
  const unknown = items.find((item) => !prices[item.priceID]);
  const priceID = items.find((item) => !prices[item.priceID]?.addOn)?.priceID ?? "";
  const addOn = items.find((item) => prices[item.priceID]?.addOn) ?? null;
  if (unknown || !priceID || !prices[record.priceID]) {
    return refusal(
      "subscription_update_invalid_item",
      `the stand-in has no amount for ${unknown?.priceID || "the plan"}`,
    );
  }
  // Paddle bills every item of a subscription on the same interval.
  if (addOn && prices[addOn.priceID].months !== prices[priceID].months) {
    return refusal("subscription_items_billing_interval_mismatch", "items bill on two intervals");
  }
  if (record.status === "past_due") {
    return refusal("subscription_update_when_past_due", "the subscription is past due");
  }
  if (record.scheduledChange) {
    return refusal("subscription_locked_pending_changes", "a change is already scheduled", 409);
  }
  const now = new Date();
  const result = prorate(record, { priceID, addOn }, now);
  if (preview) {
    const money = (amount: number) => ({ amount: String(amount), currency_code: "USD" });
    const net = result.charge - result.credit;
    return Response.json({
      data: {
        ...present(id, {
          ...record,
          priceID,
          addOn,
          startsAt: result.startsAt,
          endsAt: result.endsAt,
        }),
        currency_code: "USD",
        next_billed_at: result.endsAt,
        recurring_transaction_details: {
          totals: { total: String(billedAmount({ priceID, addOn })) },
        },
        update_summary: {
          credit: money(result.credit),
          charge: money(result.charge),
          result: { action: net < 0 ? "credit" : "charge", ...money(Math.abs(net)) },
        },
      },
      meta,
    });
  }
  if (record.declineNextUpdate) {
    record.declineNextUpdate = false;
    return refusal("subscription_payment_declined", "the payment was declined");
  }
  Object.assign(record, {
    priceID,
    addOn,
    startsAt: result.startsAt,
    endsAt: result.endsAt,
    updatedAt: now.toISOString(),
  });
  // Paddle answers with the changed subscription and reports it by webhook as well.
  void deliver("subscription.updated", id);
  return Response.json({ data: present(id, record), meta });
}

async function portal(customer: string, request: Request) {
  const input = (await request.json().catch(() => ({}))) as { subscription_ids?: string[] };
  const wanted = input.subscription_ids ?? [];
  const links = [...subscriptions.entries()]
    .filter(
      ([id, record]) =>
        customerID(record.email) === customer && (wanted.length === 0 || wanted.includes(id)),
    )
    .map(([id]) => ({
      id,
      cancel_subscription: `${origin}/portal/${id}/cancel`,
      update_subscription_payment_method: `${origin}/portal/${id}/payment`,
    }));
  return Response.json(
    {
      data: {
        id: "cpls_standin",
        customer_id: customer,
        urls: { general: { overview: `${origin}/portal/${customer}` }, subscriptions: links },
        created_at: new Date().toISOString(),
      },
      meta,
    },
    { status: 201 },
  );
}

Bun.serve({
  hostname: "127.0.0.1",
  port,
  async fetch(request) {
    const { pathname } = new URL(request.url);
    console.error(`${request.method} ${pathname}`);
    if (request.method === "POST" && pathname === "/__complete") return complete(request);
    if (request.method === "POST" && pathname === "/__set") return change(request);
    if (request.method === "GET" && pathname === "/__state") {
      return Response.json(
        Object.fromEntries([...subscriptions].map(([id, r]) => [id, present(id, r)])),
      );
    }
    const subscription = pathname.match(/^\/subscriptions\/(sub_\w+)(\/cancel|\/preview)?$/u);
    if (subscription) {
      const record = subscriptions.get(subscription[1]);
      if (!record) return notFound();
      if (request.method === "PATCH") {
        return update(subscription[1], record, request, subscription[2] === "/preview");
      }
      if (subscription[2] && request.method === "POST") {
        record.status = "canceled";
        record.updatedAt = new Date().toISOString();
        record.canceledAt = record.updatedAt;
      }
      return Response.json({ data: present(subscription[1], record), meta });
    }
    const customer = pathname.match(/^\/customers\/(ctm_\w+)(\/portal-sessions)?$/u);
    if (customer) {
      if (customer[2] && request.method === "POST") return portal(customer[1], request);
      const record = [...subscriptions.values()].find((r) => customerID(r.email) === customer[1]);
      if (!record) return notFound();
      return Response.json({
        data: { id: customer[1], email: record.email, name: "Stand-in customer", status: "active" },
        meta,
      });
    }
    return notFound();
  },
});
console.error(`Paddle stand-in on ${origin}, delivering webhooks to ${app}`);
