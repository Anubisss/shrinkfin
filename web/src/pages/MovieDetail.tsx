import { useMemo } from "react";
import { useLocation, useNavigate } from "react-router";
import { api, imageUrl, type SourceInfo } from "../api";
import { ConvertPanel, type ConvertTarget } from "../components/ConvertPanel";
import { Badge, ErrorState, Icon, Poster, Spinner, hdrTone } from "../components/ui";
import { useAsync } from "../state";
import { channelsLabel, codecLabel, formatBytes, isAtmos } from "../util";

export function MovieDetailPage({ id }: { id: string }) {
  const { data, error, loading, reload } = useAsync(() => api.item(id), [id]);
  const target: ConvertTarget | null = useMemo(
    () =>
      data
        ? {
            items: [{ id, title: data.title }],
            single: {
              audio: data.source.audio ?? [],
              defaultAudio: data.defaultAudio,
              originalLanguage: data.originalLanguage,
            },
          }
        : null,
    [data, id],
  );

  return (
    <div className="page">
      <BackLink />
      {loading && <Spinner label="Loading…" />}
      {error && <ErrorState title="Can't load this item" message={error} onRetry={reload} />}
      {data && target && (
        <div className="detail">
          <div className="detail-main">
            <div className="detail-head">
              <Poster src={imageUrl(id, 600)} title={data.item.name} className="detail-poster" />
              <div className="detail-info">
                <h1>{data.item.name}</h1>
                {data.item.year ? <div className="meta-line muted">{data.item.year}</div> : null}
              </div>
            </div>
            <SourcePanel source={data.source} />
          </div>
          <aside className="detail-side card">
            <h2 className="card-title">Convert</h2>
            <ConvertPanel target={target} />
          </aside>
        </div>
      )}
    </div>
  );
}

export function BackLink() {
  const navigate = useNavigate();
  // "default" is the key of the first page loaded in this tab: nothing to go back to.
  const canGoBack = useLocation().key !== "default";
  return (
    <button className="back-link" onClick={() => void (canGoBack ? navigate(-1) : navigate("/"))}>
      <Icon name="back" size={16} /> Back
    </button>
  );
}

/** Technical summary of a source file. */
export function SourcePanel({ source, compact }: { source: SourceInfo; compact?: boolean }) {
  const audio = source.audio ?? [];
  const subs = (source.subtitles ?? []).filter((s) => !s.external);
  return (
    <div className={compact ? "source compact" : "source card"}>
      {!compact && <h2 className="card-title">Source</h2>}
      <div className="chips">
        <Badge tone={hdrTone(source.hdr.format)}>{source.hdr.label}</Badge>
        <Badge>
          {source.width}×{source.height}
        </Badge>
        <Badge>
          {codecLabel(source.videoCodec)}
          {source.bitDepth && source.bitDepth > 8 ? ` ${source.bitDepth}-bit` : ""}
        </Badge>
        <Badge>{source.container.toUpperCase()}</Badge>
        <Badge>{formatBytes(source.size)}</Badge>
        {source.bitrate ? <Badge>{Math.round(source.bitrate / 1e6)} Mbit/s</Badge> : null}
        {source.chapters > 0 && <Badge>{source.chapters} chapters</Badge>}
      </div>
      <div className="source-cols">
        <div>
          <h3 className="mini-title">Audio · {audio.length}</h3>
          <ul className="track-table">
            {audio.map((t) => (
              <li key={t.index}>
                <span className="tt-lang">{t.languageName}</span>
                <span>
                  {codecLabel(t.codec, t.profile)} {channelsLabel(t.channels)}
                  {isAtmos(t) && " Atmos"}
                </span>
                <span className="muted tt-extra">
                  {t.bitrate
                    ? `${Math.round(t.bitrate / 1000)} kbps · ${formatBytes((t.bitrate * source.duration) / 8)}`
                    : ""}
                  {t.default ? " · default" : ""}
                </span>
              </li>
            ))}
          </ul>
        </div>
        <div>
          <h3 className="mini-title">Subtitles · {subs.length}</h3>
          {subs.length === 0 ? (
            <p className="muted small">None</p>
          ) : (
            <ul className="track-table">
              {subs.map((t) => (
                <li key={t.index}>
                  <span className="tt-lang">{t.languageName}</span>
                  <span>{codecLabel(t.codec)}</span>
                  <span className="muted tt-extra">
                    {[
                      t.forced && "forced",
                      t.hearingImpaired && "SDH",
                      t.title && !/forced|sdh/i.test(t.title) ? t.title : "",
                    ]
                      .filter(Boolean)
                      .join(" · ")}
                  </span>
                </li>
              ))}
            </ul>
          )}
        </div>
      </div>
    </div>
  );
}
