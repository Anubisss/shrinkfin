<img src="web/public/logo.svg" width="88" height="88" alt="Shrinkfin logo">

# Shrinkfin

Turn your Jellyfin movies and TV episodes into portable, high-quality MKVs to watch offline.

Shrinkfin is a small self-hosted web app. Pick a movie, or one or more episodes of a series, from your Jellyfin library, and it queues an ffmpeg conversion on the Intel iGPU (Quick Sync). You download the result and watch it offline.

- Browse and search movies and series. Source details include resolution, codec, HDR / Dolby Vision profile, size, and audio and subtitle tracks.
- One set of defaults (up to 1440p, HEVC 10-bit, ICQ 18), plus an Advanced section: resolution, quality (ICQ), HEVC / H.264, HDR handling and audio. Advanced changes are remembered in the browser until you reset them. An optional size estimate measures how big the file will be.
- The output is always MKV, with the selected audio tracks, all subtitles copied as-is. The original-language audio and English are pre-selected.
- A FIFO queue with live progress (%, fps, speed, ETA via SSE), cancel, reorder and retry. Benchmarks are recorded for every job.
- Outputs are deleted after 30 days unless you keep them longer.
- One binary, one container. No database (state is atomic JSON files) and no auth. It survives restarts.

NOTE: Converting needs Linux with an Intel iGPU (Quick Sync). Anywhere else you can still browse the library, but conversions are disabled.

## Stack

- **web** - React + Vite + TypeScript
- **api** - Go (standard library only), with the web UI embedded in the binary
- **encoder** - [jellyfin-ffmpeg](https://github.com/jellyfin/jellyfin-ffmpeg) on Intel Quick Sync
- **storage** - JSON files

## Local development

Prerequisites:

- Go 1.27+
- Node 24 (`nvm use`)
- ffmpeg

Set your Jellyfin URL and API key (in Jellyfin: **Dashboard → API Keys**), then start the app:

```bash
cp .env.example .env # fill in JELLYFIN_URL and JELLYFIN_API_KEY
make dev
```

Starts the API (http://localhost:8080) and the web UI (http://localhost:5173).

## Docker

Use the [`docker-compose.yml`](docker-compose.yml) in this repo: start it with `docker compose up -d` and open the app on http://localhost:8080

## Limitations

- One job at a time, by design: one encode saturates the iGPU.
- Linux (amd64) with an Intel iGPU only. There is no CPU encoder; without Quick Sync, conversions are disabled.
- No Dolby Vision output: DV sources become HDR10 (or HLG), P5 becomes SDR, and HDR10+ metadata is dropped.
- "Sample" clips (for testing settings) skip subtitles. ffmpeg would otherwise keep reading a sparse subtitle stream to the end of the source.
- No authentication: run it on a trusted network or behind your reverse proxy's auth.

## License

The MIT License (MIT)

Not affiliated with the Jellyfin project.

## Screenshots

<table>
  <tr>
    <td colspan="2" align="center">
      <a href=".github/readme_assets/library.png"><img src=".github/readme_assets/library.png" width="700" alt="Library: movie posters with resolution and HDR badges"></a>
      <br /><sub>The library</sub>
    </td>
  </tr>
  <tr>
    <td colspan="2" align="center">
      <a href=".github/readme_assets/movie-convert.png"><img src=".github/readme_assets/movie-convert.png" width="700" alt="Movie page: source details and the convert panel"></a>
      <br /><sub>Source details and the convert panel</sub>
    </td>
  </tr>
  <tr>
    <td align="center">
      <a href=".github/readme_assets/queue.png"><img src=".github/readme_assets/queue.png" width="400" alt="Queue: a running conversion with live progress"></a>
      <br /><sub>A conversion in progress</sub>
    </td>
    <td align="center">
      <a href=".github/readme_assets/outputs.png"><img src=".github/readme_assets/outputs.png" width="400" alt="Outputs: a finished file ready to download"></a>
      <br /><sub>Finished files</sub>
    </td>
  </tr>
</table>
