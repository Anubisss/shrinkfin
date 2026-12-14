export function formatBytes(n?: number): string {
  if (!n || n <= 0) return "–";
  const units = ["B", "KB", "MB", "GB", "TB"];
  let i = 0;
  let v = n;
  while (v >= 1000 && i < units.length - 1) {
    v /= 1000;
    i++;
  }
  return `${v >= 100 || i === 0 ? v.toFixed(0) : v.toFixed(1)} ${units[i]}`;
}

export function formatDuration(sec?: number): string {
  if (!sec || sec <= 0) return "–";
  const h = Math.floor(sec / 3600);
  const m = Math.floor((sec % 3600) / 60);
  if (h > 0) return `${h} h ${m.toString().padStart(2, "0")} min`;
  const s = Math.floor(sec % 60);
  if (m > 0) return `${m} min${s && m < 10 ? ` ${s} s` : ""}`;
  return `${Math.round(sec)} s`;
}

/** Compact clock-style duration for ETAs: 1:05:09 / 4:07. */
export function formatClock(sec?: number): string {
  if (sec === undefined || !isFinite(sec) || sec < 0) return "–";
  const s = Math.round(sec);
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  const r = s % 60;
  const mm = h > 0 ? m.toString().padStart(2, "0") : String(m);
  return `${h > 0 ? h + ":" : ""}${mm}:${r.toString().padStart(2, "0")}`;
}

export function formatDate(iso?: string): string {
  if (!iso) return "–";
  const d = new Date(iso);
  return d.toLocaleDateString(undefined, { year: "numeric", month: "short", day: "numeric" });
}

export function formatDateTime(iso?: string): string {
  if (!iso) return "–";
  const d = new Date(iso);
  return d.toLocaleString(undefined, { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit" });
}

/** "in 3 days", "in 5 hours", "tomorrow" style for expiry dates. */
export function relativeFuture(iso: string): string {
  const ms = new Date(iso).getTime() - Date.now();
  if (ms <= 0) return "now";
  const h = ms / 3_600_000;
  if (h < 1) return `in ${Math.max(1, Math.round(ms / 60_000))} min`;
  if (h < 36) return `in ${Math.round(h)} h`;
  return `in ${Math.round(h / 24)} days`;
}

export function daysUntil(iso: string): number {
  return (new Date(iso).getTime() - Date.now()) / 86_400_000;
}

export function episodeCode(season?: number, episode?: number): string {
  return `S${String(season ?? 0).padStart(2, "0")}E${String(episode ?? 0).padStart(2, "0")}`;
}

export function snapshotTitle(s: { type: string; name: string; year?: number; seriesName?: string }): string {
  if (s.type === "Episode") return s.seriesName ?? s.name;
  return s.name;
}

export function snapshotSubtitle(s: {
  type: string;
  name: string;
  year?: number;
  seasonNumber?: number;
  episodeNumber?: number;
}): string {
  if (s.type === "Episode") return `${episodeCode(s.seasonNumber, s.episodeNumber)} · ${s.name}`;
  return s.year ? String(s.year) : "";
}

export function channelsLabel(ch?: number): string {
  switch (ch) {
    case 1:
      return "1.0";
    case 2:
      return "2.0";
    case 6:
      return "5.1";
    case 8:
      return "7.1";
    default:
      return ch ? `${ch}ch` : "";
  }
}

const codecNames: Record<string, string> = {
  eac3: "E-AC-3",
  ac3: "AC-3",
  truehd: "TrueHD",
  dts: "DTS",
  aac: "AAC",
  flac: "FLAC",
  opus: "Opus",
  mp3: "MP3",
  subrip: "SRT",
  srt: "SRT",
  pgssub: "PGS",
  hdmv_pgs_subtitle: "PGS",
  ass: "ASS",
  ssa: "SSA",
  dvdsub: "VobSub",
  dvd_subtitle: "VobSub",
  mov_text: "MP4 text",
  webvtt: "WebVTT",
  hevc: "HEVC",
  h264: "H.264",
  av1: "AV1",
};

export function codecLabel(codec: string, profile?: string): string {
  const c = codec.toLowerCase();
  if (c === "dts" && profile) {
    const p = profile.toLowerCase();
    if (p.includes("ma")) return "DTS-HD MA";
    if (p.includes("x")) return "DTS:X";
    if (p.includes("hd")) return "DTS-HD";
  }
  if (c.startsWith("pcm")) return "PCM";
  return codecNames[c] ?? codec.toUpperCase();
}

export function isAtmos(t: { profile?: string; title?: string; displayTitle?: string }): boolean {
  return `${t.profile ?? ""} ${t.title ?? ""} ${t.displayTitle ?? ""}`.toLowerCase().includes("atmos");
}

export function cx(...names: (string | false | null | undefined)[]): string {
  return names.filter(Boolean).join(" ");
}

/** Usable persistent preferences (UI only; the server stores no user state). */
export function loadPref<T>(key: string, fallback: T): T {
  try {
    const raw = localStorage.getItem(`shrinkfin.${key}`);
    return raw ? { ...fallback, ...JSON.parse(raw) } : fallback;
  } catch {
    return fallback;
  }
}

export function savePref(key: string, value: unknown) {
  try {
    localStorage.setItem(`shrinkfin.${key}`, JSON.stringify(value));
  } catch {
    /* private mode */
  }
}

/** Message for anything thrown: Error objects, strings or other values. */
export function errorMessage(e: unknown): string {
  return e instanceof Error ? e.message : String(e);
}
