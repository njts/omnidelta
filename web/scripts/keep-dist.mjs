// Vite empties the output folder on every build; put back the file that
// keeps the Go embed valid when no build has run.
import { writeFileSync } from "node:fs";

writeFileSync(new URL("../../internal/ui/dist/.gitkeep", import.meta.url), "");
