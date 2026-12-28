import { resolve } from "node:path";
import {
  BUILT_IN_COLORS,
  BUILT_IN_REVISION,
  BUILT_IN_STYLES,
} from "../packages/ui/src/lib/themes/builtins";

// The Go service composes every built-in theme from this fixture of styles and colours.
const outputPath = resolve(
  import.meta.dir,
  "../apps/server/internal/services/themes/builtins.v1.json",
);
const fixture = { revision: BUILT_IN_REVISION, styles: BUILT_IN_STYLES, colors: BUILT_IN_COLORS };
await Bun.write(outputPath, `${JSON.stringify(fixture, null, 2)}\n`);
const formatter = Bun.spawn(["bunx", "oxfmt", "--write", outputPath], { stderr: "inherit" });
if ((await formatter.exited) !== 0) throw new Error("Could not format the built-in themes");
