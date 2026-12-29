import { expect, test } from "bun:test";
import { distributionPlan } from "./release-distribution-plan.mjs";

test("selects independent packages and shared build inputs", () => {
  expect(distributionPlan(["apps/server/main.go", "scripts/release-notes.mjs"])).toEqual({
    sdk: false,
    n8n: false,
    cli: false,
  });
  expect(distributionPlan(["packages/sdk/src/index.ts"])).toEqual({
    sdk: true,
    n8n: false,
    cli: false,
  });
  expect(distributionPlan(["packages/n8n-nodes-openpost/nodes/a.ts"])).toEqual({
    sdk: false,
    n8n: true,
    cli: false,
  });
  expect(distributionPlan(["apps/cli/cmd/openpost/main.go"])).toEqual({
    sdk: false,
    n8n: false,
    cli: true,
  });
  expect(distributionPlan(["bun.lock"])).toEqual({ sdk: true, n8n: true, cli: false });
  expect(distributionPlan(["apps/web/openapi.json"])).toEqual({ sdk: true, n8n: true, cli: true });
  expect(distributionPlan(["scripts/verify-published-npm-package.mjs"])).toEqual({
    sdk: true,
    n8n: false,
    cli: false,
  });
});
