import { readFile } from "node:fs/promises";
import { extname, join, normalize } from "node:path";
import { fileURLToPath } from "node:url";
import { defineConfig, type Plugin, type ProxyOptions } from "vite";
import react from "@vitejs/plugin-react";

// The brand files (tokens, fonts, marks) from this checkout, so the dev
// server shows the tokens being edited rather than the deployed ones.
const assetsDir = fileURLToPath(new URL("../assets/", import.meta.url));
const assetTypes: Record<string, string> = {
  ".css": "text/css",
  ".svg": "image/svg+xml",
  ".png": "image/png",
  ".woff2": "font/woff2",
  ".txt": "text/plain",
};
const localAssets: Plugin = {
  name: "local-assets",
  configureServer(server) {
    server.middlewares.use("/assets", (req, res, next) => {
      const path = normalize(decodeURIComponent((req.url ?? "/").split("?")[0] ?? "/"));
      if (path.includes("..")) return next();
      readFile(join(assetsDir, path))
        .then((body) => {
          res.setHeader("Content-Type", assetTypes[extname(path)] ?? "application/octet-stream");
          res.end(body);
        })
        .catch(() => next());
    });
  },
};

// The Go server the dev server proxies to; `make run` listens on :8080.
// A Sprite's private URL works too, with its token in OMNIDELTA_API_TOKEN.
const api = process.env.OMNIDELTA_API ?? "http://localhost:8080";
const token = process.env.OMNIDELTA_API_TOKEN;

const proxy: ProxyOptions = {
  target: api,
  changeOrigin: true,
  ...(token ? { headers: { Authorization: `Bearer ${token}` } } : {}),
};

// The build goes straight into the Go package that embeds it.
export default defineConfig({
  plugins: [react(), localAssets],
  build: {
    outDir: "../internal/ui/dist",
    emptyOutDir: true,
    assetsDir: "static", // /assets/ belongs to the brand files served by Go
  },
  server: {
    // The proxy adds a credential to every /api request, so no other site
    // may frame the app, as the Go server says in production. vite preview
    // takes these headers and the proxy from here.
    headers: { "X-Frame-Options": "DENY", "Content-Security-Policy": "frame-ancestors 'none'" },
    proxy: { "/api": proxy },
    // This folder, the brand files and the docs only: the repo root holds
    // git-ignored token files and the local database.
    fs: { allow: [".", "../assets", "../docs", "../INSTALL.md"] },
  },
});
