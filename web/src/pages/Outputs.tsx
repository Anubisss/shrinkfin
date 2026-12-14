import { useEffect, useState } from "react";
import { api, downloadUrl, posterUrl, type Output } from "../api";
import { Badge, EmptyState, ErrorState, Icon, Modal, Poster, Spinner, hdrTone } from "../components/ui";
import { Link } from "react-router";
import { useApp, useAsync } from "../state";
import {
  channelsLabel,
  codecLabel,
  cx,
  daysUntil,
  errorMessage,
  formatBytes,
  formatClock,
  formatDate,
  formatDuration,
  relativeFuture,
  snapshotSubtitle,
  snapshotTitle,
} from "../util";

export function OutputsPage() {
  const { outputsVersion, toast } = useApp();
  const { data, error, loading, reload, setData } = useAsync(() => api.outputs(), []);
  const [confirm, setConfirm] = useState<Output | null>(null);

  // Refresh when the server says outputs changed (new file, expiry, delete).
  useEffect(() => {
    if (outputsVersion > 0) void api.outputs().then(setData, () => {});
  }, [outputsVersion, setData]);

  const del = async (o: Output) => {
    try {
      await api.deleteOutput(o.id);
      toast("Deleted");
      setConfirm(null);
      reload();
    } catch (e) {
      toast(errorMessage(e), "error");
    }
  };
  const extend = async (o: Output) => {
    try {
      const n = await api.extendOutput(o.id);
      toast(`Kept until ${formatDate(n.expiresAt)}`);
      reload();
    } catch (e) {
      toast(errorMessage(e), "error");
    }
  };

  const outputs = data?.outputs ?? [];
  const totalSize = outputs.reduce((sum, o) => sum + o.size, 0);

  return (
    <div className="page narrow">
      <div className="page-head">
        <h1 className="page-title">Outputs</h1>
        {outputs.length > 0 && (
          <span className="outputs-total">
            <strong>{formatBytes(totalSize)}</strong>{" "}
            <span className="muted">
              in {outputs.length} {outputs.length === 1 ? "file" : "files"}
            </span>
          </span>
        )}
      </div>
      {data && (
        <p className="muted small page-sub">
          Files are deleted automatically {data.retentionDays} days after they are created. Use “Keep longer” to extend.
        </p>
      )}

      {loading && !data && <Spinner label="Loading outputs…" />}
      {error && <ErrorState title="Can't load outputs" message={error} onRetry={reload} />}
      {data && data.outputs.length === 0 && (
        <EmptyState icon="box" title="No outputs yet">
          Finished conversions show up here, ready to download. <Link to="/">Browse the library</Link>.
        </EmptyState>
      )}

      <ul className="output-list">
        {data?.outputs.map((o) => (
          <OutputCard key={o.id} o={o} onDelete={() => setConfirm(o)} onExtend={() => void extend(o)} />
        ))}
      </ul>

      {confirm && (
        <Modal
          title="Delete this file?"
          onClose={() => setConfirm(null)}
          footer={
            <>
              <button className="btn ghost" onClick={() => setConfirm(null)}>
                Keep
              </button>
              <button className="btn danger" onClick={() => void del(confirm)}>
                <Icon name="trash" size={16} /> Delete
              </button>
            </>
          }
        >
          <p>
            <strong>{confirm.fileName}</strong> ({formatBytes(confirm.size)}) will be removed from the server. This
            can't be undone.
          </p>
        </Modal>
      )}
    </div>
  );
}

function OutputCard({ o, onDelete, onExtend }: { o: Output; onDelete: () => void; onExtend: () => void }) {
  const [open, setOpen] = useState(false);
  const days = daysUntil(o.expiresAt);
  const soon = days < 3;
  const b = o.bench;
  // A sample covers only part of the source, so a size ratio would mislead.
  const ratio = b.inputSize && !o.sample ? o.size / b.inputSize : 0;
  return (
    <li className={cx("card output-card", soon && "expiring")}>
      <Poster src={o.hasPoster ? posterUrl(o.id) : undefined} title={snapshotTitle(o.item)} className="output-poster" />
      <div className="output-body">
        <div className="output-top">
          <div className="output-titles">
            <div className="job-title big">{snapshotTitle(o.item)}</div>
            <div className="muted">{snapshotSubtitle(o.item)}</div>
          </div>
        </div>
        <div className="job-badges">
          <Badge tone="status-done">Ready</Badge>
          {o.sample && <Badge>Sample</Badge>}
          {o.after && <Badge tone={hdrTone(o.after.hdr.format)}>{o.after.hdr.label}</Badge>}
          <Badge tone={soon ? "status-warn" : "neutral"} title={new Date(o.expiresAt).toLocaleString()}>
            <Icon name="clock" size={12} /> Deletes {relativeFuture(o.expiresAt)}
          </Badge>
        </div>
        <div className="output-facts">
          <Fact
            label="Size"
            value={formatBytes(o.size)}
            sub={ratio ? `${(ratio * 100).toFixed(1)}% of ${formatBytes(b.inputSize)}` : undefined}
          />
          <Fact label="Duration" value={formatDuration(o.after?.duration ?? b.encodedSec)} />
          <Fact
            label="Took"
            value={formatClock(b.elapsedSec)}
            sub={`${b.avgFps.toFixed(0)} fps · ${b.speed.toFixed(2)}×`}
          />
          <Fact label="Created" value={formatDate(o.createdAt)} />
        </div>
        <div className="output-actions">
          <a className="btn primary" href={downloadUrl(o)} download={o.fileName}>
            <Icon name="download" size={16} /> Download
          </a>
          <button className="btn" onClick={onExtend}>
            <Icon name="clock" size={16} /> Keep longer
          </button>
          <button className="btn ghost" onClick={() => setOpen((x) => !x)} aria-expanded={open}>
            Details <Icon name={open ? "up" : "down"} size={14} />
          </button>
          <button className="icon-btn danger push-right" onClick={onDelete} aria-label="Delete" title="Delete">
            <Icon name="trash" />
          </button>
        </div>
        {open && <OutputDetails o={o} />}
      </div>
    </li>
  );
}

function Fact({ label, value, sub }: { label: string; value: string; sub?: string }) {
  return (
    <div className="fact">
      <div className="stat-label">{label}</div>
      <div className="stat-value">{value}</div>
      {sub && <div className="muted tiny">{sub}</div>}
    </div>
  );
}

function OutputDetails({ o }: { o: Output }) {
  const a = o.after;
  return (
    <div className="output-details">
      <div className="before-after small">
        <div>
          <div className="ba-label">Source</div>
          <div className="ba-value">{o.before}</div>
        </div>
        <Icon name="arrow" className="ba-arrow" />
        <div>
          <div className="ba-label">Output</div>
          <div className="ba-value strong">{a?.summary ?? o.plan?.summary}</div>
        </div>
      </div>
      {a && (
        <dl className="kv">
          <dt>File</dt>
          <dd className="mono">{o.fileName}</dd>
          <dt>Video</dt>
          <dd>
            {a.width}×{a.height} · {codecLabel(a.videoCodec)} {a.bitDepth}-bit · {(a.bitrate / 1e6).toFixed(1)} Mbit/s
            overall
          </dd>
          <dt>Audio</dt>
          <dd>
            {(a.audio ?? [])
              .map(
                (t) =>
                  `${t.languageName} ${codecLabel(t.codec)} ${channelsLabel(t.channels)}${t.default ? " (default)" : ""}`,
              )
              .join(", ") || "–"}
          </dd>
          <dt>Subtitles</dt>
          <dd>
            {(a.subtitles ?? []).length
              ? (a.subtitles ?? []).map((t) => `${t.languageName}${t.forced ? " forced" : ""}`).join(", ")
              : "none"}
          </dd>
          <dt>Encoder</dt>
          <dd>
            {o.bench.encoderName} ({o.bench.pipeline}) · {o.bench.frames.toLocaleString()} frames
          </dd>
          {o.plan?.notes?.length ? (
            <>
              <dt>Notes</dt>
              <dd>{o.plan.notes.join(" ")}</dd>
            </>
          ) : null}
        </dl>
      )}
    </div>
  );
}
