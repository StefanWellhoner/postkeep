import { lazy, Suspense } from "react";
import { Route, Routes } from "react-router";
import "./App.css";
import { SideNav, ToastProvider } from "./components";
import SettingsPage from "./pages/SettingsPage";

const OverviewPage = lazy(() => import("./pages/OverviewPage"));
const NotFoundPage = lazy(() => import("./pages/NotFoundPage"));

const navigation = [
  {
    items: [{ label: "Overview", to: "/", end: true }],
  },
  {
    label: "Inbox",
    items: [
      { label: "Events", to: "/events" },
      { label: "Webhook endpoints", to: "/webhooks" },
    ],
  },
  {
    label: "Processing",
    items: [
      { label: "Jobs", to: "/jobs" },
      { label: "Queues", to: "/queues" },
    ],
  },
  {
    label: "Routing",
    items: [
      { label: "Routing rules", to: "/routing" },
      { label: "HTTP targets", to: "/targets" },
    ],
  },
];

function App() {
  return (
    <ToastProvider>
      <div className="app">
        <SideNav
          title="Postkeep"
          subtitle="postkeepd · pi-5.local"
          sections={navigation}
          footerLinks={[{ label: "Settings", to: "/settings" }]}
          meta="v0.4.0 · build 3f2a9c1"
          detail="Retention 7 days · SQLite"
        />
        <main className="app__main">
          <Suspense fallback={null}>
            <Routes>
              <Route path="/" element={<OverviewPage />} />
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
