import { useEffect, useMemo, useRef, useState } from "react";
import {
  api,
  type ItemPlan,
  type OriginalLanguage,
  type PlanRequest,
  type Settings,
  type SizeEstimate,
  type Track,
} from "../api";
import { useNavigate } from "react-router";
import { useApp, useResettableState } from "../state";
import { channelsLabel, codecLabel, cx, errorMessage, formatBytes, isAtmos, loadPref, savePref } from "../util";
import { Badge, Checkbox, Icon, ProgressBar, Spinner } from "./ui";

export interface ConvertTarget {
  items: { id: string; title: string }[];
  /** Single item: pick exact tracks. */
  single?: { audio: Track[]; defaultAudio: number[]; originalLanguage: OriginalLanguage };
  /** Several items (season, multi-select): pick languages, applied to each. */
  multi?: { languages: { code: string; name: string; count: number }[]; defaultLanguages: string[] };
}

/** A size estimate for one exact request; shown only while that request is current. */
type EstimateState =
  | { request: PlanRequest; status: "running"; progress: number }
  | { request: PlanRequest; status: "done"; result: SizeEstimate }
  | { request: PlanRequest; status: "error"; error: string };

/** Where the Advanced changes are remembered between visits (only the differences from the defaults). */
const PREFS_KEY = "settings";

/** The quality slider's range (ICQ) and the surround bitrates offered, in kbps. */
const QUALITY_MIN = 15;
const QUALITY_MAX = 30;
const AUDIO_BITRATES = [384, 448, 640, 768, 1024];

/** The settings that differ from the defaults. */
function changedSettings(defaults: Settings, s: Settings): Partial<Settings> {
  return Object.fromEntries(
    Object.entries(s).filter(([k, v]) => defaults[k as keyof Settings] !== v),
  ) as Partial<Settings>;
}

/** The Advanced fields, in display order, and how each value reads. */
const SETTING_LABELS: [keyof Settings, (v: Settings[keyof Settings]) => string][] = [
  ["maxHeight", (v) => (v === 0 ? "source resolution" : v === 2160 ? "4K" : `${v}p`)],
  ["codec", (v) => (v === "h264" ? "H.264" : "HEVC")],
  ["quality", (v) => `ICQ ${v}`],
  ["hdr", (v) => (v === "sdr" ? "SDR" : "HDR auto")],
  ["audioCodec", (v) => (v === "copy" ? "copy audio" : v === "eac3" ? "E-AC-3" : v === "aac" ? "AAC" : "audio auto")],
  ["audioBitrate", (v) => `${v} kbps`],
];

function settingLabel(key: keyof Settings, value: Settings[keyof Settings]): string {
  return SETTING_LABELS.find(([k]) => k === key)?.[1](value) ?? String(value);
}

// Stable empty defaults, so resettable state isn't reset on every render.
const NO_TRACKS: number[] = [];
const NO_LANGS: string[] = [];

export function ConvertPanel({ target, onQueued }: { target: ConvertTarget; onQueued?: () => void }) {
  const { meta, toast } = useApp();
  const navigate = useNavigate();
  // Advanced changes saved when the panel opened (applied on top of the defaults).
  const [initialPrefs] = useState(() => loadPref<Partial<Settings>>(PREFS_KEY, {}));

  // null until the user changes something; until then defaults + saved changes are shown.
  const [chosen, setSettings] = useState<Settings | null>(null);
  const [sample, setSample] = useState(false);
  const [sampleStart, setSampleStart] = useState("10");
  const [sampleLen, setSampleLen] = useState("60");

  // Initial settings: the server's defaults plus the saved Advanced changes.
  const initial = useMemo((): Settings | null => {
    if (!meta) return null;
    const s: Settings = { ...meta.defaults };
    // Take only known, valid values, in case the saved changes are stale.
    const c = initialPrefs;
    if (c.maxHeight !== undefined && [0, 720, 1080, 1440, 2160].includes(c.maxHeight)) s.maxHeight = c.maxHeight;
    if (c.codec === "hevc" || c.codec === "h264") s.codec = c.codec;
    const q = c.quality;
    if (q !== undefined && Number.isInteger(q) && q >= QUALITY_MIN && q <= QUALITY_MAX) s.quality = q;
    if (c.hdr === "auto" || c.hdr === "sdr") s.hdr = c.hdr;
    if (c.audioCodec !== undefined && ["auto", "eac3", "aac", "copy"].includes(c.audioCodec))
      s.audioCodec = c.audioCodec;
    if (c.audioBitrate !== undefined && AUDIO_BITRATES.includes(c.audioBitrate)) s.audioBitrate = c.audioBitrate;
    return s;
  }, [meta, initialPrefs]);
  const settings = chosen ?? initial;
  // Advanced starts open when saved changes apply; after that only the user opens or closes it.
  const [advancedOpen, setAdvancedOpen] = useState<boolean | null>(null);
  const startOpen = !!meta && !!initial && Object.keys(changedSettings(meta.defaults, initial)).length > 0;

  // Audio selection.
  const [tracks, setTracks] = useResettableState<number[]>(target.single, target.single?.defaultAudio ?? NO_TRACKS);
  const [langs, setLangs] = useResettableState<string[]>(target.multi, target.multi?.defaultLanguages ?? NO_LANGS);

  const effective: Settings | null = useMemo(() => {
    if (!settings) return null;
    const s = { ...settings };
    if (sample) {
      s.clipStart = Math.max(0, (parseFloat(sampleStart) || 0) * 60);
      s.clipDuration = Math.max(5, parseFloat(sampleLen) || 60);
    } else {
      s.clipStart = 0;
      s.clipDuration = 0;
    }
    return s;
  }, [settings, sample, sampleStart, sampleLen]);

  // Without any language-tagged audio there is nothing to pick: each item then keeps its default track choice.
  const noLanguages = !!target.multi && target.multi.languages.length === 0;
  const audioValid = target.single ? tracks.length > 0 : langs.length > 0 || noLanguages;

  const request = useMemo(() => {
    if (!effective) return null;
    return {
      items: target.items.map((i) => ({ itemId: i.id, audioStreams: target.single ? tracks : undefined })),
      audioLanguages: target.multi ? langs : undefined,
      settings: effective,
    };
  }, [effective, target, tracks, langs]);

  // Live preview (debounced).
  const [previewResult, setPreviewResult] = useState<{
    request: PlanRequest;
    plans: ItemPlan[] | null;
    error: string | null;
  } | null>(null);
  useEffect(() => {
    if (!request || !audioValid) return undefined;
    const ctrl = new AbortController();
    const t = setTimeout(() => {
      api.plan(request, ctrl.signal).then(
        (plans) => setPreviewResult({ request, plans, error: null }),
        (e: unknown) => {
          if (ctrl.signal.aborted) return;
          // Keep showing the last good preview next to the error.
          setPreviewResult((r) => ({ request, plans: r?.plans ?? null, error: errorMessage(e) }));
        },
      );
    }, 350);
    return () => {
      clearTimeout(t);
      ctrl.abort();
    };
  }, [request, audioValid]);
  const preview = previewResult?.plans ?? null;
  const previewError = previewResult?.error ?? null;
  const previewLoading = !!request && audioValid && previewResult?.request !== request;

  // Measured size estimate. Any change to the settings or the
  // tracks makes a new request: the old estimate no longer applies, and a
  // running one is stopped.
  const [estimate, setEstimate] = useState<EstimateState | null>(null);
  const estimateCtrl = useRef<AbortController | null>(null);
  useEffect(() => {
    if (estimate?.status === "running" && estimate.request !== request) estimateCtrl.current?.abort();
  }, [estimate, request]);
  useEffect(() => () => estimateCtrl.current?.abort(), []);
  const currentEstimate = estimate?.request === request ? estimate : null;
  const startEstimate = () => {
    if (!request) return;
    estimateCtrl.current?.abort();
    const ctrl = new AbortController();
    estimateCtrl.current = ctrl;
    const req = request;
    setEstimate({ request: req, status: "running", progress: 0 });
    api
      .estimate(req, (progress) => setEstimate({ request: req, status: "running", progress }), ctrl.signal)
      .then(
        (result) => setEstimate({ request: req, status: "done", result }),
        (e: unknown) => {
          if (!ctrl.signal.aborted) setEstimate({ request: req, status: "error", error: errorMessage(e) });
        },
      );
  };
  const cancelEstimate = () => {
    estimateCtrl.current?.abort();
    setEstimate(null);
  };

  const [submitting, setSubmitting] = useState(false);

  if (!meta || !settings || !effective) return <Spinner label="Loading options…" />;

  const update = (patch: Partial<Settings>) => {
    setSettings((s) => {
      const next = { ...(s ?? settings), ...patch };
      savePref(PREFS_KEY, changedSettings(meta.defaults, next));
      return next;
    });
  };
  const resetSettings = () => {
    setSettings({ ...meta.defaults });
    savePref(PREFS_KEY, {});
  };
  const changes = changedSettings(meta.defaults, settings);
  // A bitrate change does nothing while the audio is copied, so it isn't listed then.
  const changedKeys = SETTING_LABELS.map(([k]) => k).filter(
    (k) => k in changes && !(k === "audioBitrate" && settings.audioCodec === "copy"),
  );
  const customized = changedKeys.length > 0;

  const submit = async () => {
    if (!request) return;
    setSubmitting(true);
    try {
      const jobs = await api.createJobs(request);
      toast(jobs.length === 1 ? "Added to the queue" : `Added ${jobs.length} items to the queue`);
      onQueued?.();
      void navigate("/queue");
    } catch (e) {
      toast(errorMessage(e), "error");
    } finally {
      setSubmitting(false);
    }
  };

  const errors = preview?.filter((p) => p.error) ?? [];
  const first = preview?.find((p) => p.plan);

  return (
    <div className="convert">
      <section className="convert-section">
        <div className="section-label">
          Audio
          {target.single && (
            <span className="section-aside">
              Original: {target.single.originalLanguage.name}
              <span className="muted"> · {target.single.originalLanguage.source}</span>
            </span>
          )}
        </div>
        {target.single && (
          <div className="track-list">
            {target.single.audio.map((t) => {
              const checked = tracks.includes(t.index);
              const last = checked && tracks.length === 1;
              return (
                <Checkbox
                  key={t.index}
                  checked={checked}
                  disabled={last}
                  onChange={(v) =>
                    setTracks((cur) =>
                      v ? [...cur, t.index].toSorted((a, b) => a - b) : cur.filter((x) => x !== t.index),
                    )
                  }
                >
                  <span className="track-main">
                    <strong>{t.languageName}</strong> {codecLabel(t.codec, t.profile)} {channelsLabel(t.channels)}
                    {isAtmos(t) && <Badge tone="accent">Atmos</Badge>}
                    {t.default && <Badge>default</Badge>}
                  </span>
                  <TrackSub track={t} />
                </Checkbox>
              );
            })}
          </div>
        )}
        {target.multi && (
          <>
            <div className="track-list">
              {target.multi.languages.map((l) => {
                const checked = langs.includes(l.code);
                const last = checked && langs.length === 1;
                return (
                  <Checkbox
                    key={l.code}
                    checked={checked}
                    disabled={last}
                    onChange={(v) => setLangs((cur) => (v ? [...cur, l.code] : cur.filter((x) => x !== l.code)))}
                  >
                    <span className="track-main">
                      <strong>{l.name}</strong>
                    </span>
                    <span className="track-sub">
                      in {l.count} of {target.items.length} items
                    </span>
                  </Checkbox>
                );
              })}
            </div>
            {noLanguages ? (
              <p className="hint">
                The audio tracks of these items have no language set, so each item keeps its best audio track.
              </p>
            ) : (
              <p className="hint">
                The best track of each selected language is used in every item. Items without any of them keep their
                original-language track.
              </p>
            )}
          </>
        )}
      </section>

      <details
        className={cx("advanced", customized && "customized")}
        open={advancedOpen ?? startOpen}
        onToggle={(e) => setAdvancedOpen(e.currentTarget.open)}
      >
        <summary>
          <span className="advanced-title">Advanced</span>
          {customized ? (
            <>
              <Badge tone="accent">Custom</Badge>
              <span className="advanced-changes">
                {changedKeys.map((k, i) => (
                  <span key={k}>
                    {i > 0 && " · "}
                    <span className="nowrap">{settingLabel(k, settings[k])}</span>
                  </span>
                ))}
              </span>
              <button
                type="button"
                className="btn small reset-settings"
                title="Reset to defaults"
                onClick={(e) => {
                  e.preventDefault(); // don't open or close the section
                  resetSettings();
                }}
              >
                Reset
              </button>
            </>
          ) : (
            <span className="muted">Defaults · resolution, quality, HDR, audio</span>
          )}
        </summary>
        <div className="adv-grid">
          <label className="field">
            <span>Resolution</span>
            <select value={settings.maxHeight} onChange={(e) => update({ maxHeight: Number(e.target.value) })}>
              <option value={720}>720p</option>
              <option value={1080}>1080p</option>
              <option value={1440}>1440p</option>
              <option value={2160}>4K (2160p)</option>
              <option value={0}>Same as source</option>
            </select>
          </label>
          <label className="field">
            <span>Video codec</span>
            <select value={settings.codec} onChange={(e) => update({ codec: e.target.value as Settings["codec"] })}>
              <option value="hevc">HEVC 10-bit (recommended)</option>
              <option value="h264">H.264 8-bit (SDR only)</option>
            </select>
          </label>
          <label className="field">
            <span>
              Quality <span className="muted">ICQ {settings.quality}</span>
            </span>
            <input
              type="range"
              min={QUALITY_MIN}
              max={QUALITY_MAX}
              value={settings.quality}
              onChange={(e) => update({ quality: Number(e.target.value) })}
            />
            <span className="range-ends muted">
              <span>Better, bigger file</span>
              <span>Smaller file</span>
            </span>
          </label>
          <label className="field">
            <span>HDR</span>
            <select value={settings.hdr} onChange={(e) => update({ hdr: e.target.value as Settings["hdr"] })}>
              <option value="auto">Auto (keep HDR)</option>
              <option value="sdr">Tone-map to SDR</option>
            </select>
          </label>
          <label className="field">
            <span>Audio codec</span>
            <select
              value={settings.audioCodec}
              onChange={(e) => update({ audioCodec: e.target.value as Settings["audioCodec"] })}
            >
              <option value="auto">Auto (copy if compatible, else E-AC-3)</option>
              <option value="eac3">E-AC-3 (Dolby Digital Plus)</option>
              <option value="aac">AAC</option>
              <option value="copy">Copy original (large)</option>
            </select>
          </label>
          <label className="field">
            <span>Surround bitrate</span>
            <select
              value={settings.audioBitrate}
              disabled={settings.audioCodec === "copy"}
              title={settings.audioCodec === "copy" ? "Not used: the original audio is copied" : undefined}
              onChange={(e) => update({ audioBitrate: Number(e.target.value) })}
            >
              {AUDIO_BITRATES.map((b) => (
                <option key={b} value={b}>
                  {b} kbps
                </option>
              ))}
            </select>
          </label>
        </div>
        <div className="sample-row">
          <Checkbox checked={sample} onChange={setSample}>
            <span className="track-main">Encode a short sample only</span>
            <span className="track-sub">Check quality before converting a whole season. Samples skip subtitles.</span>
          </Checkbox>
          {sample && (
            <div className="input-row sample-inputs">
              <label className="field compact">
                <span>Start (min)</span>
                <input type="number" min={0} value={sampleStart} onChange={(e) => setSampleStart(e.target.value)} />
              </label>
              <label className="field compact">
                <span>Length (s)</span>
                <input type="number" min={5} value={sampleLen} onChange={(e) => setSampleLen(e.target.value)} />
              </label>
            </div>
          )}
        </div>
      </details>

      <section className="convert-section result">
        <div className="section-label">
          Result
          {previewLoading && <span className="spinner small" aria-label="Updating" />}
        </div>
        {previewError && <p className="error-text">{previewError}</p>}
        {first?.plan && (
          <>
            <div className="result-rows">
              <ResultRow label="Video" from={first.before} to={first.plan.summary} />
              {first.plan.audio.map((a, i, all) => (
                <ResultRow
                  key={a.sourceIndex}
                  label={i === 0 ? "Audio" : ""}
                  from={`${a.languageName} ${a.sourceLabel}`}
                  to={a.action === "copy" ? "copied as-is" : `${a.label} · ${a.bitrateKbps} kbps`}
                  badge={a.default && all.length > 1 ? "default" : undefined}
                />
              ))}
            </div>
            {!sample && meta.gpu ? (
              <EstimateSize
                state={currentEstimate}
                onStart={startEstimate}
                onCancel={cancelEstimate}
                multi={target.items.length > 1}
              />
            ) : null}
            {first.plan.notes.length > 0 && (
              <ul className="notes">
                {first.plan.notes.map((n) => (
                  <li key={n}>
                    <Icon name="info" size={14} /> {n}
                  </li>
                ))}
              </ul>
            )}
            {target.items.length > 1 && (
              <p className="hint">
                Showing {first.title}. The same rules apply to all {target.items.length} items.
              </p>
            )}
          </>
        )}
        {errors.length > 0 && (
          <ul className="notes error">
            {errors.map((e) => (
              <li key={e.itemId}>
                <Icon name="alert" size={14} /> {e.title || e.itemId}: {e.error}
              </li>
            ))}
          </ul>
        )}
      </section>

      <div className="convert-actions">
        {!meta.gpu && (
          <p className="notice">
            <Icon name="alert" size={16} /> Conversions are disabled:{" "}
            {meta.gpuError ?? "Intel Quick Sync is not available"}.
          </p>
        )}
        <button
          className="btn primary big"
          disabled={!meta.gpu || submitting || !audioValid || errors.length > 0 || !preview}
          onClick={() => void submit()}
        >
          {submitting
            ? "Adding…"
            : target.items.length === 1
              ? "Add to queue"
              : `Add ${target.items.length} items to queue`}
        </button>
      </div>
    </div>
  );
}

/** The track's own title plus its bitrate, unless the title already has one. */
function TrackSub({ track: t }: { track: Track }) {
  const kbps = t.bitrate && !/\bkbps\b/i.test(t.title ?? "") ? `${Math.round(t.bitrate / 1000)} kbps` : "";
  const text = [t.title, kbps].filter(Boolean).join(" · ");
  return text ? <span className="track-sub">{text}</span> : null;
}

/** One line of the result: what the source has, and what the output gets. */
function ResultRow({ label, from, to, badge }: { label: string; from: string; to: string; badge?: string }) {
  return (
    <>
      <div className="result-label">{label}</div>
      <div className="result-value">
        <div className="result-from">
          <Segments text={from} />
        </div>
        <div className="result-to">
          <Icon name="arrow" size={13} className="result-arrow" />
          <Segments text={to} />
          {badge && <Badge>{badge}</Badge>}
        </div>
      </div>
    </>
  );
}

/** "SDR · 1080p · HEVC 10-bit": wraps only between the parts, never inside one. */
function Segments({ text }: { text: string }) {
  const parts = text.split(" · ");
  return parts.map((p, i) => (
    <span key={i} className="result-part">
      {p}
      {i < parts.length - 1 && " ·"}
    </span>
  ));
}

/**
 * ICQ spends whatever bitrate the picture needs, so the size is
 * measured on request: the server encodes a few short test clips.
 */
function EstimateSize({
  state,
  onStart,
  onCancel,
  multi,
}: {
  state: EstimateState | null;
  onStart: () => void;
  onCancel: () => void;
  multi: boolean;
}) {
  const result = state?.status === "done" ? state.result : null;
  return (
    <div className="estimate">
      <div className="result-size">
        <span className="muted">Estimated size</span>
        {result ? (
          <span>
            <strong>≈ {formatBytes(result.estimatedSize)}</strong>
            <span className="muted"> · video {result.videoKbps.toLocaleString()} kbps</span>
          </span>
        ) : state?.status === "running" ? (
          <button className="btn ghost small" onClick={onCancel}>
            Cancel
          </button>
        ) : (
          <button className="btn small" onClick={onStart}>
            {state?.status === "error" ? "Try again" : "Estimate"}
          </button>
        )}
      </div>
      {state?.status === "running" && (
        <>
          <ProgressBar value={state.progress * 100} indeterminate={state.progress === 0} />
          <p className="hint">Encoding short test clips with these settings… {Math.round(state.progress * 100)}%</p>
        </>
      )}
      {state?.status === "error" && <p className="error-text">{state.error}</p>}
      {result && (
        <p className="hint">
          Measured from {result.clips} test clips ({Math.round(result.sampledSec)} s of video)
          {multi ? ` of ${result.title}` : ""}. Expect the real file to differ by up to about 15%.
        </p>
      )}
      {!state && (
        <p className="hint">
          Encodes {multi ? "a few short clips of the first item" : "a few short clips"} on the GPU to measure it. Takes
          about a minute.
        </p>
      )}
    </div>
  );
}
