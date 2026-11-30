import { Navigate, Route, Routes, useLocation, useParams } from "react-router";
import { ReadOnlyBand } from "./components/ReadOnlyBand";
import { useLiveEvents } from "./api/live";
import { useWorkspaces } from "./api/queries";
import { CommandPalette, useCommandPalette } from "./components/CommandPalette";
import { Masthead } from "./components/Masthead";
import { ActivityPage } from "./pages/ActivityPage";
import { AgentPage } from "./pages/AgentPage";
import { AppPage } from "./pages/AppPage";
import { AppsPage } from "./pages/AppsPage";
import { DocsPage } from "./pages/DocsPage";
import { LandingPage } from "./pages/LandingPage";
import { LivePage } from "./pages/LivePage";
import { FlowPage } from "./pages/FlowPage";
import { HomePage } from "./pages/HomePage";
import { NotFoundPage } from "./pages/NotFoundPage";
import { SettingsPage } from "./pages/SettingsPage";
import { SetupPage } from "./pages/SetupPage";
import { UpdatesPage } from "./pages/UpdatesPage";

/** Old addresses by workspace number lead to the app's page. */
function OldAddress() {
  const { id } = useParams();
  const { pathname } = useLocation();
  const list = useWorkspaces();
  if (!list.data) return null;
  const ws = list.data.find((w) => w.workspace.id === Number(id))?.workspace;
  if (!ws) return <NotFoundPage />;
  const tab = pathname.endsWith("/stack") ? "/dependencies" : pathname.endsWith("/report") ? "/report" : "";
  return <Navigate replace to={`/apps/${ws.owner}/${ws.repo}${tab}`} />;
}

/**
 * The app. As the read-only copy on the public page's Sprite it shows the
 * screens that only read, from the data published there, and changes nothing.
 */
export function App({ readOnly = false }: { readOnly?: boolean }) {
  const live = useLiveEvents(!readOnly);
  const palette = useCommandPalette();
  return (
    <>
      <a className="skip" href="#main">
        Skip to content
      </a>
      <Masthead live={live} readOnly={readOnly} onSearch={() => palette.setOpen(true)} />
      {readOnly && <ReadOnlyBand />}
      <main id="main" tabIndex={-1}>
        {readOnly ? (
          <Routes>
            <Route path="/" element={<HomePage />} />
            <Route path="/updates" element={<UpdatesPage />} />
            <Route path="/activity" element={<ActivityPage />} />
            <Route path="/week" element={<AgentPage />} />
            <Route path="/docs" element={<DocsPage />} />
            <Route path="/docs/:page" element={<DocsPage />} />
            <Route path="/apps/*" element={<Navigate replace to="/updates" />} />
            <Route path="*" element={<NotFoundPage />} />
          </Routes>
        ) : (
        <Routes>
          <Route path="/" element={<HomePage />} />
          <Route path="/week" element={<AgentPage />} />
          <Route path="/updates" element={<UpdatesPage />} />
          <Route path="/apps" element={<AppsPage />} />
          <Route path="/apps/:owner/:repo" element={<AppPage tab="updates" />} />
          <Route path="/apps/:owner/:repo/flow" element={<AppPage tab="flow" />} />
          <Route path="/apps/:owner/:repo/dependencies" element={<AppPage tab="dependencies" />} />
          <Route path="/apps/:owner/:repo/report" element={<AppPage tab="report" />} />
          <Route path="/flow" element={<FlowPage />} />
          <Route path="/activity" element={<ActivityPage />} />
          <Route path="/settings" element={<SettingsPage />} />
          <Route path="/setup" element={<SetupPage />} />
          <Route path="/live" element={<LivePage source="/api/live" />} />
          <Route path="/landing" element={<LandingPage source="/api/live" embedded />} />
          <Route path="/docs" element={<DocsPage />} />
          <Route path="/docs/:page" element={<DocsPage />} />
          <Route path="/w/:id/*" element={<OldAddress />} />
          <Route path="/w/:id" element={<OldAddress />} />
          <Route path="*" element={<NotFoundPage />} />
        </Routes>
        )}
      </main>
      <CommandPalette open={palette.open} onOpenChange={palette.setOpen} />
    </>
  );
}
