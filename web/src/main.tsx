import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { BrowserRouter } from "react-router";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import * as Tooltip from "@radix-ui/react-tooltip";
import { ApiError } from "./api/client";
import { App } from "./App";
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

const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      staleTime: 30_000,
      // A 404 or a 400 will not change on retry; a dropped connection might.
      retry: (failures, err) => !(err instanceof ApiError && err.status >= 400 && err.status < 500) && failures < 2,
    },
  },
});

const root = document.getElementById("root");
if (!root) throw new Error("index.html has no #root element");

createRoot(root).render(
  <StrictMode>
    <QueryClientProvider client={queryClient}>
      <BrowserRouter>
        <Tooltip.Provider delayDuration={300}>
          <App />
        </Tooltip.Provider>
      </BrowserRouter>
    </QueryClientProvider>
  </StrictMode>,
);
