import { defineConfig, type ProxyOptions } from "vite";
import react from "@vitejs/plugin-react";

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
  plugins: [react()],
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
    proxy: { "/api": proxy, "/assets": proxy },
    // This folder, the brand files and the docs only: the repo root holds
    // git-ignored token files and the local database.
    fs: { allow: [".", "../assets", "../docs", "../INSTALL.md"] },
  },
});
