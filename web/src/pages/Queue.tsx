import { useState } from "react";
import { api, imageUrl, type Job } from "../api";
import { Badge, EmptyState, Icon, Poster, ProgressBar } from "../components/ui";
import { Link } from "react-router";
import { useApp } from "../state";
import { cx, errorMessage, formatBytes, formatClock, formatDateTime, snapshotSubtitle, snapshotTitle } from "../util";

const posterFor = (j: Job) => imageUrl(j.item.seriesId || j.item.itemId, 300);

export function QueuePage() {
  const { jobs, toast } = useApp();
  const running = jobs.filter((j) => j.status === "running");
  const queued = jobs.filter((j) => j.status === "queued");
  const finished = jobs.filter((j) => j.status === "failed" || j.status === "cancelled" || j.status === "interrupted");

  const act = async (fn: () => Promise<void>, ok?: string) => {
    try {
      await fn();
      if (ok) toast(ok);
    } catch (e) {
      toast(errorMessage(e), "error");
    }
  };

  if (jobs.length === 0) {
    return (
      <div className="page">
        <h1 className="page-title">Queue</h1>
        <EmptyState icon="list" title="Nothing in the queue">
          Pick movies or episodes in the <Link to="/">library</Link> to convert them.
        </EmptyState>
      </div>
    );
  }

  return (
    <div className="page narrow">
      <h1 className="page-title">Queue</h1>

      {running.map((j) => (
        <RunningCard key={j.id} job={j} onCancel={() => void act(() => api.cancelJob(j.id), "Cancelling…")} />
      ))}

      {queued.length > 0 && (
        <section className="list-section">
          <h2 className="section-title">
            Up next <span className="muted">{queued.length}</span>
          </h2>
          <ul className="job-list">
            {queued.map((j, i) => (
              <li key={j.id} className="job-row">
                <span className="job-pos muted">{i + 1}</span>
                <Poster src={posterFor(j)} title={snapshotTitle(j.item)} className="thumb" />
                <div className="job-text">
                  <div className="job-title">{snapshotTitle(j.item)}</div>
                  <div className="muted small">
                    {snapshotSubtitle(j.item)}
                    {snapshotSubtitle(j.item) ? " · " : ""}
                    {j.item.sourceSummary}
                  </div>
                  <div className="job-badges">
                    <Badge tone="status-queued">Queued</Badge>
                    {j.settings.clipDuration ? <Badge>Sample</Badge> : null}
                  </div>
                </div>
                <div className="job-actions">
                  <button
                    className="icon-btn"
                    disabled={i === 0}
                    onClick={() => void act(() => api.moveJob(j.id, "top"))}
                    aria-label="Move to top"
                    title="Move to top"
                  >
                    <Icon name="top" />
                  </button>
                  <button
                    className="icon-btn"
                    disabled={i === 0}
                    onClick={() => void act(() => api.moveJob(j.id, "up"))}
                    aria-label="Move up"
                    title="Move up"
                  >
                    <Icon name="up" />
                  </button>
                  <button
                    className="icon-btn"
                    disabled={i === queued.length - 1}
                    onClick={() => void act(() => api.moveJob(j.id, "down"))}
                    aria-label="Move down"
                    title="Move down"
                  >
                    <Icon name="down" />
                  </button>
                  <button
                    className="icon-btn danger"
                    onClick={() => void act(() => api.cancelJob(j.id), "Removed from queue")}
                    aria-label="Remove"
                    title="Remove"
                  >
                    <Icon name="x" />
                  </button>
                </div>
              </li>
            ))}
          </ul>
        </section>
      )}

      {finished.length > 0 && (
        <section className="list-section">
          <h2 className="section-title">Needs attention</h2>
          <ul className="job-list">
            {finished.map((j) => (
              <FinishedRow key={j.id} job={j} act={act} />
            ))}
          </ul>
        </section>
      )}
    </div>
  );
}

function RunningCard({ job, onCancel }: { job: Job; onCancel: () => void }) {
  const p = job.progress;
  const pct = p?.percent ?? 0;
  const starting = !p || (p.frame === 0 && pct === 0);
  return (
    <div className="card running-card">
      <Poster src={posterFor(job)} title={snapshotTitle(job.item)} className="running-poster" />
      <div className="running-body">
        <div className="running-top">
          <div>
            <div className="job-title big">{snapshotTitle(job.item)}</div>
            <div className="muted">{snapshotSubtitle(job.item)}</div>
          </div>
          <button className="btn danger-ghost" onClick={onCancel}>
            <Icon name="x" size={16} /> Cancel
          </button>
        </div>
        <div className="job-badges">
          <Badge tone="status-running">Converting</Badge>
          {job.plan && <Badge>{job.plan.encoderName}</Badge>}
        </div>
        <div className="progress-block">
          <div className="progress-head">
            <span className="pct">{starting ? "Starting…" : `${pct.toFixed(1)}%`}</span>
            {!starting && <span className="muted">ETA {formatClock(p?.eta)}</span>}
          </div>
          <ProgressBar value={pct} indeterminate={starting} />
          <div className="stats">
            <Stat label="Speed" value={p?.speed ? `${p.speed.toFixed(2)}×` : "–"} />
            <Stat label="FPS" value={p?.fps ? p.fps.toFixed(1) : "–"} />
            <Stat label="Elapsed" value={formatClock(p?.elapsed)} />
            <Stat label="Written" value={formatBytes(p?.size)} />
          </div>
        </div>
        {job.plan && (
          <div className="before-after small">
            <div>
              <div className="ba-label">Source</div>
              <div className="ba-value">{job.item.sourceSummary}</div>
            </div>
            <Icon name="arrow" className="ba-arrow" />
            <div>
              <div className="ba-label">Output</div>
              <div className="ba-value strong">{job.plan.summary}</div>
            </div>
          </div>
        )}
      </div>
    </div>
  );
}

function Stat({ label, value }: { label: string; value: string }) {
  return (
    <div className="stat">
      <div className="stat-label">{label}</div>
      <div className="stat-value">{value}</div>
    </div>
  );
}

function FinishedRow({ job, act }: { job: Job; act: (fn: () => Promise<void>, ok?: string) => Promise<void> }) {
  const [open, setOpen] = useState(false);
  const tone = job.status === "failed" ? "status-failed" : job.status === "interrupted" ? "status-warn" : "neutral";
  const label = job.status === "failed" ? "Failed" : job.status === "interrupted" ? "Interrupted" : "Cancelled";
  return (
    <li className="job-row finished">
      <Poster src={posterFor(job)} title={snapshotTitle(job.item)} className="thumb" />
      <div className="job-text">
        <div className="job-title">{snapshotTitle(job.item)}</div>
        <div className="muted small">
          {snapshotSubtitle(job.item)} {job.finishedAt ? `· ${formatDateTime(job.finishedAt)}` : ""}
        </div>
        <div className="job-badges">
          <Badge tone={tone}>{label}</Badge>
        </div>
        {job.error && job.status !== "cancelled" && (
          <button className={cx("error-box", open && "open")} onClick={() => setOpen((o) => !o)}>
            {job.error}
          </button>
        )}
      </div>
      <div className="job-actions wrap">
        <button className="btn" onClick={() => void act(() => api.retryJob(job.id), "Queued again")}>
          <Icon name="retry" size={16} /> Retry
        </button>
        <button
          className="icon-btn"
          onClick={() => void act(() => api.cancelJob(job.id))}
          aria-label="Dismiss"
          title="Dismiss"
        >
          <Icon name="x" />
        </button>
      </div>
    </li>
  );
}
