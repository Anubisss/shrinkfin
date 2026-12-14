import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { api, type Job, type Meta } from "./api";
import { errorMessage } from "./util";

// ---------------------------------------------------------------------------
// Global app state: server meta, live jobs (SSE), an outputs change counter
// and toasts.

interface Toast {
  id: number;
  text: string;
  kind: "info" | "error";
}

interface AppState {
  meta: Meta | null;
  metaError: string | null;
  jobs: Job[];
  outputsVersion: number;
  connected: boolean;
  toast: (text: string, kind?: Toast["kind"]) => void;
  toasts: Toast[];
}

const Ctx = createContext<AppState | null>(null);

export function AppProvider({ children }: { children: ReactNode }) {
  const [meta, setMeta] = useState<Meta | null>(null);
  const [metaError, setMetaError] = useState<string | null>(null);
  const [jobs, setJobs] = useState<Job[]>([]);
  const [outputsVersion, setOutputsVersion] = useState(0);
  const [connected, setConnected] = useState(true);
  const [toasts, setToasts] = useState<Toast[]>([]);
  const nextId = useRef(1);

  const toast = useCallback((text: string, kind: Toast["kind"] = "info") => {
    const id = nextId.current++;
    setToasts((t) => [...t, { id, text, kind }]);
    setTimeout(() => setToasts((t) => t.filter((x) => x.id !== id)), kind === "error" ? 6000 : 3500);
  }, []);

  useEffect(() => {
    api
      .meta()
      .then(setMeta)
      .catch((e) => setMetaError(e.message));
  }, []);

  // Server-sent events: the server pushes the full job list on every change
  // (and about once per second while a job runs).
  useEffect(() => {
    let es: EventSource | null = null;
    let retry: ReturnType<typeof setTimeout> | undefined;
    const open = () => {
      es = new EventSource("/api/events");
      es.addEventListener("open", () => setConnected(true));
      es.addEventListener("jobs", (e) => setJobs(JSON.parse(e.data) ?? []));
      es.addEventListener("outputs", () => setOutputsVersion((v) => v + 1));
      es.addEventListener("error", () => {
        setConnected(false);
        if (es?.readyState === EventSource.CLOSED) {
          es.close();
          retry = setTimeout(open, 3000);
        }
      });
    };
    open();
    return () => {
      es?.close();
      clearTimeout(retry);
    };
  }, []);

  const value = useMemo(
    () => ({ meta, metaError, jobs, outputsVersion, connected, toast, toasts }),
    [meta, metaError, jobs, outputsVersion, connected, toast, toasts],
  );
  return <Ctx.Provider value={value}>{children}</Ctx.Provider>;
}

export function useApp(): AppState {
  const v = useContext(Ctx);
  if (!v) throw new Error("useApp outside AppProvider");
  return v;
}

/** Fetch helper with loading/error state. */
// Re-runs fn when the deps change (compared by value) or on reload(). The
// previous data stays visible while reloading. "loading" is derived: the
// latest result belongs to an older request.
export function useAsync<T>(fn: () => Promise<T>, deps: unknown[]) {
  const [tick, setTick] = useState(0);
  const key = `${JSON.stringify(deps)}#${tick}`;
  const fnRef = useRef(fn);
  useEffect(() => {
    fnRef.current = fn;
  });
  const [result, setResult] = useState<{ key: string; data: T | null; error: string | null } | null>(null);
  useEffect(() => {
    let alive = true;
    fnRef.current().then(
      (data) => alive && setResult({ key, data, error: null }),
      (e: unknown) => alive && setResult((r) => ({ key, data: r?.data ?? null, error: errorMessage(e) })),
    );
    return () => {
      alive = false;
    };
  }, [key]);
  const setData = useCallback((data: T) => setResult((r) => (r ? { ...r, data } : r)), []);
  const reload = useCallback(() => setTick((t) => t + 1), []);
  const loading = result?.key !== key;
  return { data: result?.data ?? null, error: loading ? null : (result?.error ?? null), loading, reload, setData };
}

/**
 * State that resets to `initial` whenever `key` changes (e.g. a new item is
 * shown), without a reset effect and the extra render it causes.
 */
export function useResettableState<T>(key: unknown, initial: T) {
  const [state, setState] = useState<{ key: unknown; value: T } | null>(null);
  const value = state && state.key === key ? state.value : initial;
  const set = useCallback(
    (next: T | ((prev: T) => T)) =>
      setState((cur) => {
        const prev = cur && cur.key === key ? cur.value : initial;
        return { key, value: typeof next === "function" ? (next as (p: T) => T)(prev) : next };
      }),
    [key, initial],
  );
  return [value, set] as const;
}
