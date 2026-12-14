import { useMemo, useState } from "react";
import { api, imageUrl, type EpisodeInfo, type SeriesDetail } from "../api";
import { ConvertPanel, type ConvertTarget } from "../components/ConvertPanel";
import { Badge, Checkbox, ErrorState, Icon, Modal, Poster, Spinner, hdrTone } from "../components/ui";
import { useAsync } from "../state";
import { cx, episodeCode, formatBytes, formatDuration } from "../util";
import { BackLink, SourcePanel } from "./MovieDetail";

export function SeriesDetailPage({ id }: { id: string }) {
  const { data, error, loading, reload } = useAsync(() => api.seriesDetail(id), [id]);
  const [selected, setSelected] = useState<string[]>([]);
  const [expanded, setExpanded] = useState<string | null>(null);
  const [converting, setConverting] = useState(false);

  const allIds = useMemo(() => data?.seasons.flatMap((s) => s.episodes.map((e) => e.id)) ?? [], [data]);
  const setMany = (ids: string[], on: boolean) =>
    setSelected((cur) => (on ? [...new Set([...cur, ...ids])] : cur.filter((x) => !ids.includes(x))));
  // Keep queue order = episode order, whatever order they were clicked in.
  const ordered = useMemo(() => allIds.filter((x) => selected.includes(x)), [allIds, selected]);

  return (
    <div className="page">
      <BackLink />
      {loading && <Spinner label="Loading episodes…" />}
      {error && <ErrorState title="Can't load this series" message={error} onRetry={reload} />}
      {data && (
        <>
          <div className="detail-head series-head">
            <Poster
              src={data.series.hasPoster ? imageUrl(id, 600) : undefined}
              title={data.series.name}
              className="detail-poster"
            />
            <div className="detail-info">
              <h1>{data.series.name}</h1>
              {data.series.year ? <div className="meta-line muted">{data.series.year}</div> : null}
            </div>
          </div>

          {data.seasons.map((season) => {
            const ids = season.episodes.map((e) => e.id);
            const all = ids.every((x) => selected.includes(x));
            const some = ids.some((x) => selected.includes(x));
            const size = season.episodes.reduce((a, e) => a + (e.source?.size ?? 0), 0);
            return (
              <section key={season.number} className="season">
                <div className="season-head">
                  <Checkbox checked={all} onChange={(v) => setMany(ids, v)}>
                    <span className="season-title">{season.name}</span>
                  </Checkbox>
                  <span className="muted small">
                    {season.episodes.length} episodes · {formatBytes(size)}
                    {some && !all ? ` · ${ids.filter((x) => selected.includes(x)).length} selected` : ""}
                  </span>
                </div>
                <ul className="episodes">
                  {season.episodes.map((ep) => (
                    <EpisodeRow
                      key={ep.id}
                      ep={ep}
                      checked={selected.includes(ep.id)}
                      onToggle={(v) => setMany([ep.id], v)}
                      expanded={expanded === ep.id}
                      onExpand={() => setExpanded((x) => (x === ep.id ? null : ep.id))}
                    />
                  ))}
                </ul>
              </section>
            );
          })}

          {ordered.length > 0 && (
            <div className="action-bar">
              <span>
                <strong>{ordered.length}</strong> {ordered.length === 1 ? "episode" : "episodes"}
              </span>
              <button className="btn ghost" onClick={() => setSelected([])}>
                Clear
              </button>
              <button className="btn primary" onClick={() => setConverting(true)}>
                Convert
              </button>
            </div>
          )}
          {converting && (
            <EpisodesConvert
              series={data}
              ids={ordered}
              onClose={() => setConverting(false)}
              onQueued={() => setSelected([])}
            />
          )}
        </>
      )}
    </div>
  );
}

function EpisodeRow({
  ep,
  checked,
  onToggle,
  expanded,
  onExpand,
}: {
  ep: EpisodeInfo;
  checked: boolean;
  onToggle: (v: boolean) => void;
  expanded: boolean;
  onExpand: () => void;
}) {
  const s = ep.source;
  return (
    <li className={cx("episode", checked && "selected")}>
      <div className="episode-row">
        <Checkbox checked={checked} onChange={onToggle}>
          <span className="sr-only">Select {ep.name}</span>
        </Checkbox>
        <button className="episode-body" onClick={() => onToggle(!checked)}>
          <Poster src={ep.hasImage ? imageUrl(ep.id, 180) : undefined} title={ep.name} wide className="episode-thumb" />
          <span className="episode-text">
            <span className="episode-title">
              <span className="muted">{episodeCode(ep.season, ep.episode)}</span> {ep.name}
            </span>
            {s && (
              <span className="episode-meta">
                <Badge tone={hdrTone(s.hdr.format)}>{s.hdr.format === "dv" ? "DV" : s.hdr.label}</Badge>
                <span className="muted small">
                  {s.width >= 3200 ? "4K" : `${s.height}p`} · {formatBytes(s.size)} · {formatDuration(s.duration)} ·{" "}
                  {(s.audio ?? []).length} audio · {(s.subtitles ?? []).length} subs
                </span>
              </span>
            )}
          </span>
        </button>
        <button className="icon-btn" onClick={onExpand} aria-expanded={expanded} aria-label="Show tracks">
          <Icon name={expanded ? "up" : "down"} />
        </button>
      </div>
      {expanded && s && (
        <div className="episode-detail">
          <SourcePanel source={s} compact />
        </div>
      )}
    </li>
  );
}

function EpisodesConvert({
  series,
  ids,
  onClose,
  onQueued,
}: {
  series: SeriesDetail;
  ids: string[];
  onClose: () => void;
  onQueued: () => void;
}) {
  // The first episode's details give the original-language guess (same for
  // the whole series) and, for a single episode, the exact track list.
  const first = useAsync(() => api.item(ids[0]), [ids[0]]);
  const episodes = useMemo(
    () => series.seasons.flatMap((s) => s.episodes).filter((e) => ids.includes(e.id)),
    [series, ids],
  );
  const target: ConvertTarget | null = useMemo(() => {
    const d = first.data;
    if (!d) return null;
    const items = episodes.map((e) => ({ id: e.id, title: `${episodeCode(e.season, e.episode)} ${e.name}` }));
    if (ids.length === 1) {
      return {
        items,
        single: { audio: d.source.audio ?? [], defaultAudio: d.defaultAudio, originalLanguage: d.originalLanguage },
      };
    }
    const langs = new Map<string, { code: string; name: string; count: number }>();
    for (const e of episodes) {
      const seen = new Set<string>();
      for (const t of e.source?.audio ?? []) {
        if (!t.language || seen.has(t.language)) continue;
        seen.add(t.language);
        const x = langs.get(t.language) ?? { code: t.language, name: t.languageName, count: 0 };
        x.count++;
        langs.set(t.language, x);
      }
    }
    const list = [...langs.values()].toSorted((a, b) => b.count - a.count || a.name.localeCompare(b.name));
    const defaults = new Set([d.originalLanguage.code, "eng"]);
    const picked = list.filter((l) => defaults.has(l.code)).map((l) => l.code);
    return {
      items,
      // Neither the original language nor English present: start with the most common one.
      multi: { languages: list, defaultLanguages: picked.length > 0 ? picked : list.slice(0, 1).map((l) => l.code) },
    };
  }, [first.data, episodes, ids.length]);

  return (
    <Modal
      title={
        ids.length === 1
          ? `Convert ${target?.items[0].title ?? "episode"}`
          : `Convert ${ids.length} episodes of ${series.series.name}`
      }
      onClose={onClose}
    >
      {first.loading && <Spinner label="Reading tracks…" />}
      {first.error && <p className="error-text">{first.error}</p>}
      {target && first.data && ids.length > 1 && (
        <p className="hint lead">
          Original language: <strong>{first.data.originalLanguage.name}</strong>{" "}
          <span className="muted">({first.data.originalLanguage.source})</span>
        </p>
      )}
      {target && <ConvertPanel target={target} onQueued={onQueued} />}
    </Modal>
  );
}
