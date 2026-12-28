import { describe, expect, it } from "vitest";
import {
  billingPeriods,
  hostedPlanDefinition,
  hostedPlanIDs,
  planCatalog,
  selfHostedDeployment,
  yearlyMonthsFree,
} from "./index";

describe("plan catalogue", () => {
  it("uses explicit billing periods without an implicit plan fallback", () => {
    expect(billingPeriods).toEqual(["monthly", "annual"]);
    expect(hostedPlanDefinition("missing")).toBeUndefined();
  });

  it("lists every plan once, from the smallest to the largest", () => {
    expect(planCatalog.plans.map((plan) => plan.id)).toEqual([...hostedPlanIDs]);
    for (const [index, plan] of planCatalog.plans.entries()) {
      const smaller = planCatalog.plans[index - 1];
      if (!smaller) continue;
      expect(plan.monthly_price_usd).toBeGreaterThan(smaller.monthly_price_usd);
      expect(plan.limits.social_accounts).toBeGreaterThan(smaller.limits.social_accounts);
    }
  });

  it("derives a year's price from the month's", () => {
    expect(planCatalog.purchase_terms.trial_days).toBeGreaterThan(0);
    expect(yearlyMonthsFree).toBe(12 - planCatalog.purchase_terms.yearly_months);
    expect(yearlyMonthsFree).toBeGreaterThan(0);
    for (const plan of planCatalog.plans) {
      expect(plan.annual_price_usd).toBe(
        plan.monthly_price_usd * planCatalog.purchase_terms.yearly_months,
      );
    }
  });

  it("names one product of the phone stores for each plan and period", () => {
    const products = planCatalog.plans.flatMap((plan) => Object.values(plan.store_products));
    expect(new Set(products).size).toBe(planCatalog.plans.length * billingPeriods.length);
    for (const product of products)
      expect(product).toMatch(/^com\.getpostcc\.app\.[a-z]+\.(monthly|yearly)$/u);
  });

  it("has no free plan: without a plan nothing costs money and nothing is sold", () => {
    expect(planCatalog.plans.every((plan) => plan.monthly_price_usd > 0)).toBe(true);
    expect(planCatalog.purchase_terms.card_required).toBe(true);
    // Somebody without a plan connects as many accounts as the smallest plan
    // has, so the plan picked first covers them.
    expect(planCatalog.no_plan.limits.social_accounts).toBe(
      planCatalog.plans[0]?.limits.social_accounts,
    );
  });

  it("keeps self-hosting outside the hosted plan catalogue", () => {
    expect(selfHostedDeployment.software_fee_usd).toBe(0);
    expect(planCatalog.plans).not.toContainEqual(expect.objectContaining({ id: "self-hosted" }));
  });
});
