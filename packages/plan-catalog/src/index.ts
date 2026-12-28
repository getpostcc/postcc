import rawCatalog from "./catalog.json";

// catalog.json is the one place for prices, accounts and trial days. The
// server's tables are generated from it (scripts/plan-catalog.mjs); the app,
// the website and the mails read it from here or from there.

export const hostedPlanIDs = ["founder", "team", "agency"] as const;
export const billingPeriods = ["monthly", "annual"] as const;

export type HostedPlanID = (typeof hostedPlanIDs)[number];
export type BillingPeriod = (typeof billingPeriods)[number];

/** What a plan allows. A limit a plan leaves out is unlimited. */
export interface PlanLimits {
  workspaces?: number;
  social_accounts: number;
  team_members?: number;
  /** Counts across every platform. No plan sets one today. */
  scheduled_posts_monthly?: number;
  /** Posts without a link that go to X in a calendar month: X charges for each. */
  x_posts_monthly?: number;
  media_bytes_stored: number;
  media_bytes_uploaded_monthly?: number;
}

export interface HostedPlanDefinition {
  id: HostedPlanID;
  name: string;
  description: string;
  best_for: string;
  featured: boolean;
  monthly_price_usd: number;
  /** The months of `yearly_months` paid at once for a whole year. */
  annual_price_usd: number;
  /** What the App Store and Google Play call the plan, the same in both. */
  store_products: Record<BillingPeriod, string>;
  limits: PlanLimits;
}

/** What an organization can do before it has a plan: everything but send. */
export interface NoPlanDefinition {
  limits: {
    workspaces: number;
    social_accounts: number;
    team_members: number;
    /** Zero leaves X out: X charges for every post. */
    platform_x: number;
    ai_actions_monthly: number;
    media_bytes_stored: number;
    media_bytes_uploaded_monthly: number;
  };
}

export interface PlanCatalog {
  version: string;
  purchase_terms: {
    /** Days of the trial a first plan starts with. */
    trial_days: number;
    card_required: boolean;
    due_today_usd: number;
    /** How many months a year paid at once costs. */
    yearly_months: number;
    /** Days after a payment in which it is refunded in full on request. */
    refund_days: number;
    /** Days for which publishing goes on after the payment of a renewal failed. */
    renewal_grace_days: number;
  };
  /** Whether pages and cards name X and its monthly posts. */
  show_x: boolean;
  self_hosted: {
    software_fee_usd: 0;
    documentation_url: string;
    production_checklist_url: string;
    source_url: string;
  };
  no_plan: NoPlanDefinition;
  plans: HostedPlanDefinition[];
}

const yearlyMonths = rawCatalog.purchase_terms.yearly_months;

export const planCatalog = {
  ...rawCatalog,
  plans: rawCatalog.plans.map((plan) => ({
    ...plan,
    annual_price_usd: plan.monthly_price_usd * yearlyMonths,
  })),
} as PlanCatalog;
export const purchaseTerms = planCatalog.purchase_terms;
export const selfHostedDeployment = planCatalog.self_hosted;
/** The months somebody who pays by the year does not pay for. */
export const yearlyMonthsFree = 12 - yearlyMonths;

const planByID = new Map(planCatalog.plans.map((plan) => [plan.id, plan]));

export function hostedPlanDefinition(planID: string): HostedPlanDefinition | undefined {
  return planByID.get(planID as HostedPlanID);
}
