import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

// The Go server the dev server proxies to; `make run` listens on :8080.
const api = process.env.OMNIDELTA_API ?? "http://localhost:8080";

// The build goes straight into the Go package that embeds it.
export default defineConfig({
  plugins: [react()],
  build: {
    outDir: "../internal/ui/dist",
    emptyOutDir: true,
    assetsDir: "static", // /assets/ belongs to the brand files served by Go
  },
  server: {
    proxy: { "/api": api, "/assets": api },
    fs: { allow: [".."] }, // the mark is imported from ../assets
  },
});
