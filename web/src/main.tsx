import { StrictMode, useEffect, useRef, useState } from "react";
import { createRoot } from "react-dom/client";
import {
  BrowserRouter,
  Link,
  Navigate,
  NavigationType,
  Route,
  Routes,
  useLocation,
  useNavigationType,
  useParams,
} from "react-router";
import { api, type Health } from "./api";
import { Icon, Logo } from "./components/ui";
import { LibraryPage } from "./pages/Library";
import { MovieDetailPage } from "./pages/MovieDetail";
import { OutputsPage } from "./pages/Outputs";
import { QueuePage } from "./pages/Queue";
import { SeriesDetailPage } from "./pages/SeriesDetail";
import { AppProvider, useApp } from "./state";
import { cx } from "./util";
import "./styles.css";

function App() {
  const { pathname: path } = useLocation();
  const { jobs, toasts, connected, meta } = useApp();
  useScrollToTopOnNavigate(path);
  const active = jobs.filter((j) => j.status === "queued" || j.status === "running").length;
  const attention = jobs.filter((j) => j.status === "failed" || j.status === "interrupted").length;
  const section = path.startsWith("/queue") ? "queue" : path.startsWith("/outputs") ? "outputs" : "library";

  const nav = [
    { id: "library", label: "Library", icon: "film", to: "/" },
    { id: "queue", label: "Queue", icon: "list", to: "/queue", badge: active || undefined, alert: attention > 0 },
    { id: "outputs", label: "Outputs", icon: "box", to: "/outputs" },
  ];

  return (
    <>
      <header className="header">
        <div className="header-inner">
          <Link className="brand" to="/">
            <Logo size={28} />
            <span>Shrinkfin</span>
          </Link>
          <nav className="nav" aria-label="Main">
            {nav.map((n) => (
              <Link
                key={n.id}
                to={n.to}
                className={cx("nav-link", section === n.id && "active")}
                aria-current={section === n.id ? "page" : undefined}
              >
                <Icon name={n.icon} size={18} />
                <span className="nav-label">{n.label}</span>
                {n.badge ? <span className="nav-badge">{n.badge}</span> : n.alert ? <span className="nav-dot" /> : null}
              </Link>
            ))}
          </nav>
        </div>
      </header>
      {!connected && <div className="banner">Reconnecting to the Shrinkfin server…</div>}
      {meta && !meta.gpu && (
        <div className="banner">
          Conversions are disabled: {meta.gpuError ?? "Intel Quick Sync is not available"}. Browsing and downloads still
          work.
        </div>
      )}
      <main>
        <Routes>
          <Route path="/" element={<LibraryPage />} />
          <Route path="/movie/:id" element={<MovieRoute />} />
          <Route path="/series/:id" element={<SeriesRoute />} />
          <Route path="/queue" element={<QueuePage />} />
          <Route path="/outputs" element={<OutputsPage />} />
          <Route path="*" element={<Navigate to="/" replace />} />
        </Routes>
        <Footer />
      </main>
      <div className="toasts" aria-live="polite">
        {toasts.map((t) => (
          <div key={t.id} className={cx("toast", t.kind === "error" && "toast-error")}>
            {t.text}
          </div>
        ))}
      </div>
    </>
  );
}

// The detail pages are keyed by id so their state resets when the id changes.
function MovieRoute() {
  const { id = "" } = useParams();
  return <MovieDetailPage key={id} id={id} />;
}

function SeriesRoute() {
  const { id = "" } = useParams();
  return <SeriesDetailPage key={id} id={id} />;
}

/** New pages start at the top; back/forward (POP) leaves scrolling to the browser. */
function useScrollToTopOnNavigate(path: string) {
  const type = useNavigationType();
  const prev = useRef(path);
  useEffect(() => {
    if (prev.current === path) return;
    prev.current = path;
    if (type !== NavigationType.Pop) window.scrollTo({ top: 0 });
  }, [path, type]);
}

/** Small footer: the Jellyfin server and its version (linking to its web UI), and the project on GitHub. */
function Footer() {
  const [h, setH] = useState<Health | null>(null);
  useEffect(() => {
    api
      .health()
      .then(setH)
      .catch(() => setH(null));
  }, []);
  const jf = h?.jellyfin;
  return (
    <footer className="footer">
      {jf && (
        <a
          href={jf.url}
          target="_blank"
          rel="noreferrer"
          title={jf.reachable ? `${jf.serverName} · ${jf.url}` : jf.error}
        >
          {jf.reachable ? `Jellyfin ${jf.version}` : "Jellyfin is unreachable"}
        </a>
      )}
      <a href="https://github.com/Anubisss/shrinkfin" target="_blank" rel="noreferrer">
        GitHub
      </a>
    </footer>
  );
}

const root = document.getElementById("root");
if (!root) throw new Error("index.html has no #root element");

createRoot(root).render(
  <StrictMode>
    <BrowserRouter>
      <AppProvider>
        <App />
      </AppProvider>
    </BrowserRouter>
  </StrictMode>,
);
