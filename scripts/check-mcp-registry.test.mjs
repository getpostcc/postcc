import assert from "node:assert/strict";
import test from "node:test";

import { validateMCPRegistryOwnership } from "./check-mcp-registry.mjs";

const manifest = {
  name: "io.github.rodrgds/openpost",
  version: "1.32.3",
  remotes: [{ type: "streamable-http", url: "https://app.openpo.st/mcp" }],
};
const docs = "## Registry listing version and compatibility\n";

test("accepts one documented immutable registry publication", () => {
  assert.equal(validateMCPRegistryOwnership({ manifest, docs }), "1.32.3");
});

test("rejects range, prerelease, and changed remote metadata", () => {
  for (const version of ["1.x", "1.32.3-next.1", "v1.32.3"]) {
    assert.throws(
      () =>
        validateMCPRegistryOwnership({
          manifest: { ...manifest, version },
          docs,
        }),
      /stable semantic version/,
    );
  }
  assert.throws(
    () =>
      validateMCPRegistryOwnership({
        manifest: {
          ...manifest,
          remotes: [{ type: "streamable-http", url: "https://example.com/mcp" }],
        },
        docs,
      }),
    /canonical managed MCP endpoint/,
  );
});
