import { Route, Routes } from "react-router";
import { useLiveEvents } from "./api/live";
import { Masthead } from "./components/Masthead";
import { AllReposPage } from "./pages/AllReposPage";
import { BoardPage } from "./pages/BoardPage";
import { NotFoundPage } from "./pages/NotFoundPage";
import { ReposPage } from "./pages/ReposPage";
import { SettingsPage } from "./pages/SettingsPage";
import { ReportPage } from "./pages/ReportPage";
import { StackPage } from "./pages/StackPage";

export function App() {
  const live = useLiveEvents();
  return (
    <>
      <a className="skip" href="#main">
        Skip to content
      </a>
      <Masthead live={live} />
      <main id="main" tabIndex={-1}>
        <Routes>
          <Route path="/" element={<ReposPage />} />
          <Route path="/w/:id" element={<BoardPage />} />
          <Route path="/w/:id/stack" element={<StackPage />} />
          <Route path="/w/:id/report" element={<ReportPage />} />
          <Route path="/all" element={<AllReposPage />} />
          <Route path="/settings" element={<SettingsPage />} />
          <Route path="*" element={<NotFoundPage />} />
        </Routes>
      </main>
    </>
  );
}
