import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { BrowserRouter, Route, Routes } from "react-router";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import * as Tooltip from "@radix-ui/react-tooltip";
import { ApiError } from "./api/client";
import { App } from "./App";
import { LandingPage } from "./pages/LandingPage";
import { LivePage } from "./pages/LivePage";
import { PublicView } from "./lib/public";
import "./styles/base.css";
import "./styles/layout.css";
import "./styles/board.css";
import "./styles/components.css";
import "./styles/stack.css";
import "./styles/report.css";
import "./styles/apps.css";
import "./styles/signs.css";
import "./styles/flow.css";
import "./styles/agent.css";
import "./styles/settings.css";
import "./styles/docs.css";
import "./styles/landing.css";
import "./styles/home.css";
import "./styles/focus.css";
import "./styles/polish.css";

const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      staleTime: 30_000,
      // A 404 or a 400 will not change on retry; a dropped connection might.
      retry: (failures, err) => !(err instanceof ApiError && err.status >= 400 && err.status < 500) && failures < 2,
    },
  },
});

// On the public page's own Sprite, the server marks the page: it shows the
// front page, and under /app a read-only copy of the app, from the data the
// agent publishes there every hour.
const publicPage = document.documentElement.dataset.mode === "live";
const publicApp = publicPage && /^\/app(\/|$)/.test(window.location.pathname);

const root = document.getElementById("root");
if (!root) throw new Error("index.html has no #root element");

createRoot(root).render(
  <StrictMode>
    <QueryClientProvider client={queryClient}>
      <Tooltip.Provider delayDuration={300}>
        {publicApp ? (
          <BrowserRouter basename="/app">
            <PublicView.Provider value={true}>
              <App readOnly />
            </PublicView.Provider>
          </BrowserRouter>
        ) : (
          <BrowserRouter>
            {publicPage ? (
              <Routes>
                <Route path="/live" element={<LivePage source="/live.json" />} />
                <Route path="*" element={<LandingPage source="/live.json" />} />
              </Routes>
            ) : (
              <App />
            )}
          </BrowserRouter>
        )}
      </Tooltip.Provider>
    </QueryClientProvider>
  </StrictMode>,
);
