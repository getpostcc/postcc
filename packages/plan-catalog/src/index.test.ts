import { describe, expect, it } from "vitest";
import {
  addOnForPlan,
  billingPeriods,
  hostedPlanDefinition,
  planCatalog,
  selfHostedDeployment,
} from "./index";

describe("plan catalogue", () => {
  it("uses explicit billing periods without an implicit plan fallback", () => {
    expect(billingPeriods).toEqual(["monthly", "annual"]);
    expect(hostedPlanDefinition("missing")).toBeUndefined();
  });

  it("keeps purchase terms and prices complete", () => {
    expect(planCatalog.purchase_terms.trial_days).toBeGreaterThan(0);
    expect(planCatalog.plans.length).toBeGreaterThan(0);
    for (const plan of planCatalog.plans) {
      expect(plan.monthly_price_usd).toBeGreaterThan(0);
      expect(plan.annual_price_usd).toBeGreaterThan(plan.monthly_price_usd);
    }
  });

  it("offers each plan at most one add-on, priced for both periods", () => {
    const addOns = Object.values(planCatalog.add_ons);
    for (const plan of planCatalog.plans) {
      // A subscription bills one add-on item beside the plan's.
      expect(addOns.filter((addOn) => addOn.plans.includes(plan.id)).length).toBeLessThanOrEqual(1);
    }
    for (const addOn of addOns) {
      expect(addOn.monthly_price_usd).toBeGreaterThan(0);
      expect(addOn.annual_price_usd).toBeGreaterThan(addOn.monthly_price_usd);
      expect(addOn.annual_price_usd).toBeLessThan(addOn.monthly_price_usd * 12);
      // A cap can only be set for a plan that offers the add-on.
      for (const planID of Object.keys(addOn.max_quantity)) {
        expect(addOn.plans).toContain(planID);
      }
    }
    expect(addOnForPlan("missing")).toBeUndefined();
  });

  it("keeps self-hosting outside the hosted plan catalogue", () => {
    expect(selfHostedDeployment.software_fee_usd).toBe(0);
    expect(planCatalog.plans).not.toContainEqual(expect.objectContaining({ id: "self-hosted" }));
  });
});
