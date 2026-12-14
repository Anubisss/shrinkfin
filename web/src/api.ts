// Types mirror the Go JSON structures in internal/*.

export interface HDRInfo {
  format: "dv" | "hdr10" | "hdr10plus" | "hlg" | "sdr";
  dvProfile?: number;
  dvCompat?: number;
  hasEl?: boolean;
  hdr10Plus?: boolean;
  label: string;
}

export interface Track {
  index: number;
  codec: string;
  language: string;
  languageName: string;
  title?: string;
  displayTitle?: string;
  profile?: string;
  channels?: number;
  channelLayout?: string;
  bitrate?: number;
  default?: boolean;
  forced?: boolean;
  hearingImpaired?: boolean;
  external?: boolean;
}

export interface SourceInfo {
  mediaSourceId: string;
  container: string;
  path?: string;
  size: number;
  duration: number;
  bitrate?: number;
  videoIndex: number;
  width: number;
  height: number;
  videoCodec: string;
  videoProfile?: string;
  bitDepth?: number;
  frameRate?: number;
  hdr: HDRInfo;
  audio: Track[] | null;
  subtitles: Track[] | null;
  chapters: number;
}

export interface ItemSnapshot {
  itemId: string;
  type: "Movie" | "Episode";
  name: string;
  year?: number;
  seriesId?: string;
  seriesName?: string;
  seasonNumber?: number;
  episodeNumber?: number;
  countries?: string[];
  source?: SourceInfo;
  sourceSummary?: string;
}

export interface LibraryItem {
  id: string;
  type: string;
  name: string;
  year?: number;
  resolution?: string;
  hdr?: string;
  hdrFormat?: string;
  videoCodec?: string;
  size?: number;
  duration?: number;
  episodes?: number;
  seasons?: number;
  hasPoster: boolean;
  added?: string;
}

export interface OriginalLanguage {
  code: string;
  name: string;
  source: string;
}

export interface ItemDetail {
  item: ItemSnapshot;
  title: string;
  source: SourceInfo;
  summary: string;
  originalLanguage: OriginalLanguage;
  defaultAudio: number[];
}

export interface EpisodeInfo {
  id: string;
  name: string;
  season: number;
  episode: number;
  source?: SourceInfo;
  summary: string;
  hasImage: boolean;
}

export interface SeriesDetail {
  series: LibraryItem;
  countries?: string[];
  seasons: { number: number; name: string; episodes: EpisodeInfo[] }[];
}

export interface Settings {
  maxHeight: number;
  codec: "hevc" | "h264";
  quality: number;
  hdr: "auto" | "sdr";
  audioCodec: "auto" | "eac3" | "aac" | "copy";
  audioBitrate: number;
  clipStart?: number;
  clipDuration?: number;
}

export interface Meta {
  version: string;
  /** The settings every conversion starts with; Advanced changes them. */
  defaults: Settings;
  retentionDays: number;
  /** Quick Sync works; conversions are disabled otherwise (gpuError says why). */
  gpu: boolean;
  gpuError?: string;
  openCL: boolean;
}

export interface AudioPlan {
  sourceIndex: number;
  language: string;
  languageName: string;
  action: "copy" | "encode";
  codec: string;
  channels: number;
  bitrateKbps: number;
  label: string;
  sourceLabel: string;
  default: boolean;
}

export interface SubPlan {
  sourceIndex: number;
  language: string;
  languageName: string;
  codec: string;
  action: "copy" | "convert" | "drop";
  forced?: boolean;
  hearingImpaired?: boolean;
  title?: string;
}

export interface Plan {
  settings: Settings;
  encoderName: string;
  pipeline: string;
  width: number;
  height: number;
  hdr: string;
  tonemap: boolean;
  summary: string;
  audio: AudioPlan[];
  subtitles: SubPlan[];
  chapters: number;
  notes: string[];
  duration: number;
}

export interface ItemPlan {
  itemId: string;
  title: string;
  before: string;
  originalLanguage: OriginalLanguage;
  audioStreams: number[];
  plan?: Plan;
  error?: string;
}

/** Measured output size (from short test encodes). */
export interface SizeEstimate {
  itemId: string;
  title: string;
  estimatedSize: number;
  videoKbps: number;
  audioKbps: number;
  clips: number;
  sampledSec: number;
  elapsedSec: number;
}

export interface Progress {
  percent: number;
  frame: number;
  fps: number;
  speed: number;
  outTime: number;
  size: number;
  eta: number;
  elapsed: number;
}

export interface Job {
  id: string;
  status: "queued" | "running" | "failed" | "cancelled" | "interrupted";
  createdAt: string;
  startedAt?: string;
  finishedAt?: string;
  item: ItemSnapshot;
  settings: Settings;
  audioStreams?: number[];
  audioLanguages?: string[];
  plan?: Plan;
  progress?: Progress;
  error?: string;
}

export interface OutputInfo {
  width: number;
  height: number;
  videoCodec: string;
  bitDepth: number;
  hdr: HDRInfo;
  duration: number;
  size: number;
  bitrate: number;
  audio: Track[] | null;
  subtitles: Track[] | null;
  chapters: number;
  summary: string;
}

export interface Bench {
  encoderName: string;
  pipeline: string;
  elapsedSec: number;
  frames: number;
  avgFps: number;
  speed: number;
  encodedSec: number;
  inputSize: number;
  outputSize: number;
}

export interface Output {
  id: string;
  jobId: string;
  fileName: string;
  size: number;
  createdAt: string;
  expiresAt: string;
  item: ItemSnapshot;
  settings: Settings;
  sample?: boolean;
  before: string;
  after?: OutputInfo;
  plan?: Plan;
  bench: Bench;
  hasPoster: boolean;
}

export interface OutputsResponse {
  outputs: Output[];
  retentionDays: number;
}

export interface Health {
  jellyfin: { reachable: boolean; serverName?: string; version?: string; error?: string; url: string };
  hardware: { qsv: boolean; qsvError?: string; openCL: boolean; openCLError?: string; device: string };
}

export interface PlanRequest {
  items: { itemId: string; audioStreams?: number[] }[];
  audioLanguages?: string[];
  settings: Settings;
}

export class ApiError extends Error {
  status: number;
  constructor(message: string, status: number) {
    super(message);
    this.status = status;
  }
}

async function request<T>(method: string, url: string, body?: unknown, signal?: AbortSignal): Promise<T> {
  let res: Response;
  try {
    res = await fetch(url, {
      method,
      headers: body !== undefined ? { "Content-Type": "application/json" } : undefined,
      body: body !== undefined ? JSON.stringify(body) : undefined,
      signal,
    });
  } catch (e) {
    if (e instanceof DOMException && e.name === "AbortError") throw e;
    throw new ApiError("Cannot reach the Shrinkfin server.", 0);
  }
  if (res.status === 204) return undefined as T;
  const text = await res.text();
  let data: unknown = undefined;
  try {
    data = text ? JSON.parse(text) : undefined;
  } catch {
    /* not JSON */
  }
  if (!res.ok) {
    const msg = (data as { error?: string } | undefined)?.error ?? `Request failed (${res.status})`;
    throw new ApiError(msg, res.status);
  }
  return data as T;
}

/**
 * Runs a size estimate. The server streams one JSON object per line:
 * {progress} while test clips encode, then {result} or {error}. Aborting
 * the signal stops the test encodes on the server.
 */
async function estimate(
  req: PlanRequest,
  onProgress: (fraction: number) => void,
  signal: AbortSignal,
): Promise<SizeEstimate> {
  let res: Response;
  try {
    res = await fetch("/api/estimate", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(req),
      signal,
    });
  } catch (e) {
    if (e instanceof DOMException && e.name === "AbortError") throw e;
    throw new ApiError("Cannot reach the Shrinkfin server.", 0);
  }
  if (!res.ok || !res.body) {
    const data = (await res.json().catch(() => undefined)) as { error?: string } | undefined;
    throw new ApiError(data?.error ?? `Request failed (${res.status})`, res.status);
  }
  const reader = res.body.pipeThrough(new TextDecoderStream()).getReader();
  let buf = "";
  for (;;) {
    const { value, done } = await reader.read();
    if (done) break;
    buf += value;
    let nl: number;
    while ((nl = buf.indexOf("\n")) >= 0) {
      const line = buf.slice(0, nl).trim();
      buf = buf.slice(nl + 1);
      if (!line) continue;
      const msg = JSON.parse(line) as { progress?: number; result?: SizeEstimate; error?: string };
      if (msg.error) throw new ApiError(msg.error, 200);
      if (msg.result) return msg.result;
      if (msg.progress !== undefined) onProgress(msg.progress);
    }
  }
  throw new ApiError("The estimate stopped before it finished.", 0);
}

export const api = {
  meta: () => request<Meta>("GET", "/api/meta"),
  health: () => request<Health>("GET", "/api/health"),
  movies: (search = "") => request<LibraryItem[]>("GET", `/api/library/movies?search=${encodeURIComponent(search)}`),
  series: (search = "") => request<LibraryItem[]>("GET", `/api/library/series?search=${encodeURIComponent(search)}`),
  seriesDetail: (id: string) => request<SeriesDetail>("GET", `/api/series/${id}`),
  item: (id: string) => request<ItemDetail>("GET", `/api/items/${id}`),
  plan: (req: PlanRequest, signal?: AbortSignal) => request<ItemPlan[]>("POST", "/api/plan", req, signal),
  estimate,
  createJobs: (req: PlanRequest) => request<Job[]>("POST", "/api/jobs", req),
  jobs: () => request<Job[]>("GET", "/api/jobs"),
  cancelJob: (id: string) => request<void>("DELETE", `/api/jobs/${id}`),
  retryJob: (id: string) => request<void>("POST", `/api/jobs/${id}/retry`),
  moveJob: (id: string, direction: string) => request<void>("POST", `/api/jobs/${id}/move`, { direction }),
  outputs: () => request<OutputsResponse>("GET", "/api/outputs"),
  deleteOutput: (id: string) => request<void>("DELETE", `/api/outputs/${id}`),
  extendOutput: (id: string) => request<Output>("POST", `/api/outputs/${id}/extend`),
};

export const imageUrl = (id: string, h = 450) => `/api/images/${id}?h=${h}`;
export const posterUrl = (outputId: string) => `/api/outputs/${outputId}/poster`;
export const downloadUrl = (o: Output) => `/api/outputs/${o.id}/download/${encodeURIComponent(o.fileName)}`;
