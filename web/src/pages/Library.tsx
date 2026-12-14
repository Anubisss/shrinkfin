import { useEffect, useMemo, useState } from "react";
import { useNavigate } from "react-router";
import { api, imageUrl, type LibraryItem } from "../api";
import { Badge, EmptyState, ErrorState, Icon, Poster, Segmented, hdrTone } from "../components/ui";
import { useAsync } from "../state";
import { loadPref, savePref } from "../util";

type Tab = "movies" | "series";

export function LibraryPage() {
  const [tab, setTab] = useState<Tab>(() => loadPref<{ tab: Tab }>("library", { tab: "movies" }).tab);
  const [query, setQuery] = useState("");
  const [debounced, setDebounced] = useState("");

  useEffect(() => {
    const t = setTimeout(() => setDebounced(query.trim()), 250);
    return () => clearTimeout(t);
  }, [query]);
  useEffect(() => savePref("library", { tab }), [tab]);

  // Load the whole list once per tab and filter client-side: instant search,
  // and libraries of a few hundred items are tiny.
  const { data, error, loading, reload } = useAsync(() => (tab === "movies" ? api.movies() : api.series()), [tab]);
  const items = useMemo(() => {
    if (!data) return [];
    if (!debounced) return data;
    const q = debounced.toLowerCase();
    return data.filter((i) => i.name.toLowerCase().includes(q) || String(i.year ?? "").includes(q));
  }, [data, debounced]);

  const navigate = useNavigate();
  const open = (it: LibraryItem) => {
    // By the item's own type: while the other tab loads, the previous list is still shown.
    void navigate(it.type === "Series" ? `/series/${it.id}` : `/movie/${it.id}`);
  };

  return (
    <div className="page">
      <div className="toolbar">
        <Segmented
          label="Library"
          value={tab}
          onChange={setTab}
          options={[
            {
              value: "movies",
              label: (
                <>
                  <Icon name="film" size={16} /> Movies
                </>
              ),
            },
            {
              value: "series",
              label: (
                <>
                  <Icon name="tv" size={16} /> Series
                </>
              ),
            },
          ]}
        />
        <div className="search">
          <Icon name="search" size={16} />
          <input
            type="search"
            placeholder={`Search ${tab}`}
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            aria-label="Search"
          />
        </div>
      </div>

      {loading && !data && <GridSkeleton />}
      {error && <ErrorState title="Can't load the library" message={error} onRetry={reload} />}
      {data && items.length === 0 && (
        <EmptyState icon="search" title={debounced ? "Nothing found" : "This library is empty"}>
          {debounced ? `No ${tab} match “${debounced}”.` : null}
        </EmptyState>
      )}

      {items.length > 0 && (
        <div className="poster-grid">
          {items.map((it) => (
            <button key={it.id} className="poster-card" onClick={() => open(it)}>
              <div className="poster-frame">
                <Poster src={it.hasPoster ? imageUrl(it.id, 450) : undefined} title={it.name} />
                <div className="poster-badges">
                  {it.resolution && <Badge tone="dark">{it.resolution}</Badge>}
                  {it.hdrFormat && it.hdrFormat !== "sdr" && (
                    <Badge tone={hdrTone(it.hdrFormat) + " dark"}>{it.hdrFormat === "dv" ? "DV" : it.hdr}</Badge>
                  )}
                </div>
              </div>
              <div className="poster-meta">
                <div className="poster-title">{it.name}</div>
                <div className="poster-sub muted">
                  {it.year ?? ""}
                  {tab === "series" && it.episodes ? ` · ${it.episodes} episodes` : ""}
                </div>
              </div>
            </button>
          ))}
        </div>
      )}
    </div>
  );
}

export function GridSkeleton() {
  return (
    <div className="poster-grid" aria-hidden="true">
      {Array.from({ length: 18 }).map((_, i) => (
        <div key={i} className="poster-card skeleton">
          <div className="poster-frame">
            <div className="poster is-loading" />
          </div>
          <div className="poster-meta">
            <div className="sk-line" />
            <div className="sk-line short" />
          </div>
        </div>
      ))}
    </div>
  );
}
