import rawCatalog from "./catalog.json";

export const hostedPlanIDs = ["founder", "team", "agency"] as const;
export const billingPeriods = ["monthly", "annual"] as const;

export type HostedPlanID = (typeof hostedPlanIDs)[number];
export type BillingPeriod = (typeof billingPeriods)[number];

export interface PlanLimits {
  workspaces: number;
  social_accounts: number;
  /** Left out when the plan sets no monthly post limit. */
  scheduled_posts_monthly?: number;
  media_bytes_stored: number;
  media_bytes_uploaded_monthly: number;
  team_members: number;
}

export interface HostedPlanDefinition {
  id: HostedPlanID;
  name: string;
  description: string;
  best_for: string;
  monthly_price_usd: number;
  annual_price_usd: number;
  featured: boolean;
  limits: PlanLimits;
}

/** What an organization without a paid plan gets. A limit it leaves out is unlimited. */
export interface FreePlanDefinition {
  id: "free";
  name: string;
  limits: {
    workspaces: number;
    social_accounts: number;
    /** Zero leaves X out of the plan: X charges for every post. */
    platform_x: number;
    publications_monthly: number;
    ai_actions_monthly: number;
    media_bytes_stored: number;
    media_bytes_uploaded_monthly: number;
    /** Days a video's file is kept after its post went out. */
    published_video_days: number;
    team_members: number;
  };
}

/** Something a paid plan can add, bought by the unit: what one adds and which plans offer it. */
export interface AddOnDefinition {
  /** One unit on a plan billed by the month. */
  monthly_price_usd: number;
  /** One unit for a year, on a plan billed by the year. */
  annual_price_usd: number;
  social_accounts: number;
  team_members: number;
  plans: HostedPlanID[];
  /** The most units a plan can hold. A plan left out has no limit. */
  max_quantity: Partial<Record<HostedPlanID, number>>;
}

export type AddOnID = keyof PlanCatalog["add_ons"];

export interface PlanCatalog {
  version: string;
  free_plan: FreePlanDefinition;
  purchase_terms: {
    /** Days of the trial every new sign-up gets. */
    trial_days: number;
    /** The paid plan whose limits the trial lends. */
    trial_plan: HostedPlanID;
    card_required: boolean;
    due_today_usd: number;
  };
  self_hosted: {
    software_fee_usd: 0;
    documentation_url: string;
    production_checklist_url: string;
    source_url: string;
  };
  add_ons: { account: AddOnDefinition; member: AddOnDefinition };
  plans: HostedPlanDefinition[];
}

export const planCatalog = rawCatalog as PlanCatalog;
export const purchaseTerms = planCatalog.purchase_terms;
export const selfHostedDeployment = planCatalog.self_hosted;

const planByID = new Map(planCatalog.plans.map((plan) => [plan.id, plan]));

export function hostedPlanDefinition(planID: string): HostedPlanDefinition | undefined {
  return planByID.get(planID as HostedPlanID);
}

/** The add-on a plan offers, with its ID. A plan offers at most one. */
export function addOnForPlan(planID: string): { id: AddOnID; addOn: AddOnDefinition } | undefined {
  for (const id of Object.keys(planCatalog.add_ons) as AddOnID[]) {
    const addOn = planCatalog.add_ons[id];
    if (addOn.plans.includes(planID as HostedPlanID)) return { id, addOn };
  }
  return undefined;
}
