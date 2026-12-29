# Product screenshots

Canonical product images live in `assets/screenshots/` and are embedded by user
guides and marketing surfaces. They are captured deterministically (seeded
fixtures, fixed clock, 1440×960 at 2x, dark and light) by
`tests/capture/product-screenshots.spec.ts`.

## Refreshing after a UI change

Run the full pipeline from the repository root:

```sh
bun run capture:product-screenshots
```

This re-captures, optimizes to WebP, and syncs copies to the docs, marketing,
and app surfaces. Commit the changed images in the same PR as the UI change
after inspecting them. A broken locator fails the capture. A clipped label can still pass.

## Refresh the README thread

Capture the lead image in both themes with the checkout’s test database:

```sh
bun run capture:thread
```

Check the two posts, tram photo, and account preview in `main-{light,dark}.webp`. Docs and marketing use that unframed screenshot. The README uses `readme-hero-{light,dark}.webp`, with the calendar phone (`mobile-preview-{light,dark}.png`, a kept image of the retired app) overlapping the desktop on a transparent background. Check the shadows against both GitHub themes.

## Using a screenshot in the docs

Reference both schemes with the `Screenshot` component, beside the step it helps:

```mdx
<Screenshot
  src="/docs/assets/screenshots/<name>-light.webp"
  darkSrc="/docs/assets/screenshots/<name>-dark.webp"
  alt="What the image shows."
  caption="What the reader should notice."
/>
```

Then list both files in the `docs` surface in `scripts/asset-surfaces.ts` and run `bun scripts/sync-assets.mjs`. The sync fails when the surface lists an image no page references, so remove the entries when a page drops an image. For a new subject, add a capture to `tests/capture/product-screenshots.spec.ts` instead of committing a hand-taken image, so the next capture run refreshes it.

## Checklist for editor UI PRs

- Run the capture command above.
- Inspect every changed image under `assets/screenshots/`.
- Commit updated shots in the same PR; never land a visible editor change with
  stale guide screenshots.
- If a capture fails on a locator, update the capture alongside the UI — the
  locator is the tripwire that keeps the shot honest.

## Scheduled drift check

The `Product screenshots refresh` workflow re-captures weekly and opens a
review PR when images drift. It never commits to `main` directly. Merge its PR
only after reviewing the images. The refresh requires the openpost-bot GitHub App credentials.
