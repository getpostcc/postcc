import { test, expect } from "bun:test";
import { reusedDownloads } from "./release-reuse-notes.mjs";
const asset = {
  name: "openpost-server-linux-amd64",
  state: "uploaded",
  size: 10,
  digest: `sha256:${"a".repeat(64)}`,
  browser_download_url:
    "https://github.com/getopenpost/openpost/releases/download/v1.0.0/openpost-server-linux-amd64",
};
const release = { tag_name: "v1.0.0", draft: false, prerelease: false, assets: [asset] };
function dependencies(overrides = {}) {
  return {
    releases: async () => [{ ...release, tag_name: "v1.1.0", assets: [] }, release],
    paths: async () => [],
    verifyAsset: async (asset) =>
      asset.name.endsWith(".sha256")
        ? `${"a".repeat(64)}  ${asset.name.slice(0, -7)}\n`
        : undefined,
    ...overrides,
  };
}
test("changed distributions need no old downloads", async () => {
  expect(
    await reusedDownloads(
      { plan: { cli: true, sdk: true, n8n: true } },
      dependencies({
        releases: async () => {
          throw Error("unneeded lookup");
        },
      }),
    ),
  ).toBe("");
});

test("links unchanged CLI/MCP and package versions, and rejects incomplete recovery", async () => {
  const { expectedReleaseAssets } = await import("./release-assets.mjs");
  const assets = expectedReleaseAssets
    .filter((name) => /^openpost-(cli|mcp)-/.test(name))
    .map((name, index) => ({
      ...asset,
      digest: `sha256:${String(index + 1).padStart(64, "0")}`,
      name,
      browser_download_url: `https://github.com/getopenpost/openpost/releases/download/v1.0.0/${name}`,
    }));
  const options = {
    repository: "getopenpost/openpost",
    tag: "v1.2.0",
    plan: { cli: false, sdk: false, n8n: false },
  };
  const verified = [];
  const deps = dependencies({
    releases: async () => [{ ...release, assets }],
    verifyAsset: async (asset) => {
      verified.push(asset.name);
      return asset.name.endsWith(".sha256")
        ? `${assets.find((binary) => binary.name === asset.name.slice(0, -7)).digest.slice(7)}  ${asset.name.slice(0, -7)}\n`
        : undefined;
    },
    registry: async (directory) => ({ name: directory.slice(9), version: "0.1.0", pin: "v1.0.0" }),
  });
  const notes = await reusedDownloads(options, deps);
  expect(verified).toHaveLength(assets.length);
  expect(new Set(verified)).toEqual(new Set(assets.map((asset) => asset.name)));
  expect(notes).toContain("v1.0.0 downloads");
  expect(notes).toContain("wrapper pins v1.0.0");
  expect(notes).toContain("sdk/v/0.1.0");
  for (const overrides of [
    {
      verifyAsset: async (asset) =>
        asset.name.endsWith(".sha256")
          ? `${assets.find((binary) => binary.name === asset.name.slice(0, -7)).digest.slice(7)}  other-binary\n`
          : undefined,
    },
    {
      verifyAsset: async (asset) =>
        asset.name.endsWith(".sha256")
          ? `${assets.find((binary) => !binary.name.endsWith(".sha256") && binary.name !== asset.name.slice(0, -7)).digest.slice(7)}  ${asset.name.slice(0, -7)}\n`
          : undefined,
    },

    {
      verifyAsset: async (asset) =>
        asset.name.endsWith(".sha256")
          ? `${"b".repeat(64)}  ${asset.name.slice(0, -7)}\n`
          : undefined,
    },

    { releases: async () => [] },
    { releases: async () => [{ ...release, assets, draft: true }] },
    { releases: async () => [{ ...release, assets: assets.slice(1) }] },
    {
      releases: async () => [
        { ...release, assets: assets.map((asset) => ({ ...asset, digest: null })) },
      ],
    },
    {
      verifyAsset: async () => {
        throw Error("digest mismatch");
      },
    },
    { paths: async () => ["apps/cli/cmd/main.go"] },
    {
      registry: async () => {
        throw Error("unpublished package");
      },
    },
    { registry: async () => ({ name: "cli", version: "0.1.0", pin: "v0.9.0" }) },
  ])
    await expect(reusedDownloads(options, { ...deps, ...overrides })).rejects.toThrow();
});
