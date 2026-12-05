import { lazy, Suspense } from "react";
import { Route, Routes } from "react-router";
import "./App.css";
import { SideNav, StatusBadge, ToastProvider } from "./components";
import { useCountsQuery } from "./api/query";
import { navigationForCounts } from "./appNav";
import SettingsPage from "./pages/SettingsPage";

const OverviewPage = lazy(() => import("./pages/OverviewPage"));
const EventsPage = lazy(() => import("./pages/EventsPage"));
const JobsPage = lazy(() => import("./pages/JobsPage"));
const QueuesPage = lazy(() => import("./pages/QueuesPage"));
const DeadLettersPage = lazy(() => import("./pages/DeadLettersPage"));
const EventDetailPage = lazy(() => import("./pages/EventDetailPage"));
const NotFoundPage = lazy(() => import("./pages/NotFoundPage"));

function App() {
  const counts = useCountsQuery();

  return (
    <ToastProvider>
      <div className="app">
        <SideNav
          title="Postkeep"
          sections={navigationForCounts(counts.data)}
          footerLinks={[{ label: "Settings", to: "/settings" }]}
          connection={
            counts.isError ? (
              <>
                <StatusBadge color="danger">Offline</StatusBadge>
                <small>Can&apos;t reach API</small>
              </>
            ) : undefined
          }
          detail="Retention 7 days · SQLite"
        />
        <main className="app__main">
          <Suspense fallback={null}>
            <Routes>
              <Route path="/" element={<OverviewPage />} />
              <Route path="/events/:eventId" element={<EventDetailPage />} />
              <Route path="/events" element={<EventsPage />} />
              <Route path="/jobs" element={<JobsPage />} />
              <Route path="/queues" element={<QueuesPage />} />
              <Route path="/dead-letters" element={<DeadLettersPage />} />
              <Route path="/settings" element={<SettingsPage />} />
              <Route path="*" element={<NotFoundPage />} />
            </Routes>
          </Suspense>
        </main>
      </div>
    </ToastProvider>
  );
}

export default App;
