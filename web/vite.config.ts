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
    proxy: { "/api": proxy, "/assets": proxy },
    fs: { allow: [".."] }, // the mark is imported from ../assets
  },
});
