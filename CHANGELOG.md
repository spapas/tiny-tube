# Changelog

## Unreleased

### Dependencies

- Update `modernc.org/libc` to v1.83.6 and `github.com/ncruces/go-strftime`
  to v1.3.0.
- Run CI on Node.js 26 and update `actions/setup-node` to v7.2.0.
- Update the pinned `govulncheck` to v1.11.0 and `staticcheck` to v0.8.2.
- Pin the Docker base images by digest.

### Maintenance

- Add CI staticcheck and Dependabot for Go modules, GitHub Actions and Docker.

## v2.5.4

### Dependencies

- Update `golang.org/x/crypto` to v0.62.0 and the indirect
  `modernc.org/libc` (v1.83.3) and `github.com/ncruces/go-strftime` (v1.2.2)
  dependencies.
- Update the vendored hls.js player from 1.6.19 to 1.7.5.

### Maintenance

- Lowercase error strings in the CLI and i18n catalog loader, remove a dead
  test assignment and format three test files.

## v2.5.3

### Security

- Build with Go 1.27.5, which fixes the standard-library vulnerabilities
  GO-2026-7037, GO-2026-7038, GO-2026-7039 and GO-2026-7052,
  and require Go 1.26.12 or 1.27.5+ at startup.
- Update `golang.org/x/crypto`, `golang.org/x/sys`, `golang.org/x/text`
  and `modernc.org/sqlite` dependencies.

[Changes since v2.5.2](https://github.com/spapas/tiny-tube/compare/v2.5.2...v2.5.3)

## v2.5.2

### Administration

- Paginate the per-video table in `/admin/stats` at 20 rows per page; the CSV
  export still contains every video.
- Lay out the library totals as a multi-column grid instead of one tall list.

[Changes since v2.5.1](https://github.com/spapas/tiny-tube/compare/v2.5.1...v2.5.2)

## v2.5.1

### Administration

- Expand the per-video table in `/admin/stats` with category, locked list,
  original, HLS, unused HLS, subtitle, metadata, temporary and other sizes,
  total size, and a per-kind file breakdown; the CSV export gains the same
  columns. A stale `hls-*` directory is now reported as unused HLS instead of
  other files.

[Changes since v2.5.0](https://github.com/spapas/tiny-tube/compare/v2.5.0...v2.5.1)

## v2.5.0

### Administration

- Add `/admin/stats`: library sizes and file breakdown, status, container,
  category, locked-list, size and monthly distributions, HLS renditions,
  duration, segment counts, poster/storyboard coverage, views, the largest
  and most-viewed videos, and a CSV export. Duration and segments come from
  the published playlists, so no FFmpeg probe runs per page view.

[Changes since v2.4.2](https://github.com/spapas/tiny-tube/compare/v2.4.2...v2.5.0)

## v2.4.2

- Fix the CI Docker validation step, which failed on a missing `.env`
  for `docker compose config`. No application changes.

[Changes since v2.4.1](https://github.com/spapas/tiny-tube/compare/v2.4.1...v2.4.2)

## v2.4.1

- Publish the Docker image to GHCR on version tags
  (`ghcr.io/spapas/tiny-tube`, amd64/arm64, tagged `x.y.z`, `x.y`,
  `x`, `latest`).

[Changes since v2.4.0](https://github.com/spapas/tiny-tube/compare/v2.4.0...v2.4.1)

## v2.4.0

### Operations

- Optional Docker deployment: multi-stage image with the single binary
  plus FFmpeg, Compose service with a named volume, and `docs/DOCKER.md`.
  Systemd, Nginx and release archives keep working unchanged.

[Changes since v2.3.1](https://github.com/spapas/tiny-tube/compare/v2.3.1...v2.4.0)

## v2.3.1

### Security

- Local passwords need 12+ characters and must not contain the username or a
  common password; `ADMIN_PASS` seeding and admin create/reset enforce it.
  Existing hashes are not revalidated.
- Startup warns when `COOKIE_SECURE` is false on a non-loopback listener.
- `BACKUP_DIR` inside `VIDEO_DIR` is rejected; a nested backup would copy itself.
- The Nginx sample limits login/admin requests per client, because Go sees only
  the proxy address. The example unit adds a privilege/device/syscall sandbox.

[Changes since v2.3.0](https://github.com/spapas/tiny-tube/compare/v2.3.0...v2.3.1)

## v2.3.0

### Operations

- Conversion progress: active jobs report a live percentage in
  `/admin/conversions`, the watch page and `/api/video` (`progress`).
- `/admin/orphans` lists directories without metadata and deletes confirmed
  entries older than an hour (a day for upload staging); recent uploads are
  protected.
- Structured logs: `LOG_FORMAT=json|text`, `LOG_LEVEL`, and an `X-Request-ID`
  header with a matching access record that never includes the query string.

[Changes since v2.2.0](https://github.com/spapas/tiny-tube/compare/v2.2.0...v2.3.0)

## v2.2.0

### Operations

- Optional Prometheus endpoint on a separate listener (`METRICS_ADDR`):
  request counts, latency, response bytes, conversion outcomes and active
  jobs, upload bytes, counted views, throttled logins, backup health, video
  counts, storage usage, free disk space, store failures and runtime gauges.
  No new dependencies; labels never carry URLs.

[Changes since v2.1.1](https://github.com/spapas/tiny-tube/compare/v2.1.1...v2.2.0)

## v2.1.1

- Dependency updates: `go-i18n` 2.7.0, `modernc.org/sqlite` 1.63.0, `x/crypto` 0.59.0, `x/text` 0.44.0.
- CI action pins refreshed, including `actions/setup-go` v7.1.0. No application code changes.

[Changes since v2.1.0](https://github.com/spapas/tiny-tube/compare/v2.1.0...v2.1.1)

## v2.1.0

- Sticky header with grouped controls, larger touch targets and `rel=prev/next` pagination.
- Library cards use 16:9 covers with hover lift, two-line titles, scrollable filter and sort rows, and a visible result count on mobile.
- Watch page with scrollable speedbar, sticky sidebar, truncated series navigation and storyboard tooltips; share menu closes on outside click or Escape, `/` focuses search.
- Forms, admin tables and login layout refinements with sticky table headers and improved focus states.

[Changes since v2.0.1](https://github.com/spapas/tiny-tube/compare/v2.0.1...v2.1.0)

## v2.0.1

- Administration conversions page with queued, active and failed videos, per-video error messages and inline retry links.

[Changes since v2.0.0](https://github.com/spapas/tiny-tube/compare/v2.0.0...v2.0.1)

## v2.0.0

### Operations

- Operator audit log at `/admin/audit` covering uploads, edits, deletions,
  conversions, subtitles, logins, users, API keys and locked lists.
- Configurable on-disk quota (`VIDEO_DIR_QUOTA_BYTES`) with 413 rejections
  and usage display in Administration.
- Scheduled hot backups (`BACKUP_DIR`, `BACKUP_INTERVAL_HOURS`, `BACKUP_KEEP`)
  with SQLite snapshots, retention and restore documentation.

### Playback

- Adaptive HLS: 480p/720p/1080p renditions behind a measured-bandwidth master
  playlist with automatic quality selection.
- MP4/MOV originals are remuxed with `faststart` during conversion.
- Seek-preview storyboard sheets with a WebVTT index and a clickable watch-page strip.

### Library

- Multi-word search: every word must match, in any order and field, on both backends.
- Ordered video series at `/playlist` with watch-page previous/next navigation.
- Per-day view statistics for editors on the watch page.

### Upload

- Resumable chunked uploads (`POST /api/uploads` init/chunk/complete) with
  progress, retries and reload recovery; single-shot multipart stays as fallback.

[Changes since v1.2.1](https://github.com/spapas/tiny-tube/compare/v1.2.1...v2.0.0)

## v1.2.1

- Show the application version in the page footer.

[Changes since v1.2.0](https://github.com/spapas/tiny-tube/compare/v1.2.0...v1.2.1)

## v1.2.0

- Fix subtitle uploads and replacements on Windows when rooted rename returns an invalid handle.
- Serialize locked-list removal with video assignment and omit share keys from sample Nginx access logs.
- Build with Go 1.27.4 and require the November Go security patches at startup.
- Retry failed conversions from the watch page or generate HLS for existing original-only videos.
- Encode new HLS streams as H.264 4:2:0 for browser compatibility.
- Keep workers from reclaiming conversions already requeued during shutdown.
- Show free disk space and conversion counts in Administration.
- Configure the initial interface language with `DEFAULT_LANGUAGE`.
- Add a Linux systemd example and backup, restore, upgrade and smoke-check instructions.

[Changes since v1.1.0](https://github.com/spapas/tiny-tube/compare/v1.1.0...v1.2.0)

## v1.1.0

### Playback

- Share a link that opens a video at the current playback position. For locked videos, the link retains the valid list key used to open the page.
- Add clickable chapters by starting description lines with `MM:SS` or `H:MM:SS` followed by a title.
- Resume unfinished videos in the same browser or start over. Timestamp links take precedence, and finishing a video clears its saved position.
- Upload, replace or remove a WebVTT subtitle file per language from the edit page. Viewers can select subtitles with HLS or original-file playback. Subtitles follow the video's access rules.

### Interface and documentation

- Added German, Spanish, French, Italian and Chinese interface translations alongside Greek and English.
- Updated the language menu and made Greek the initial interface language. The browser remembers the viewer's choice.
- Expanded the installation guide, added screenshots and included the MIT license.

[Changes since v1.0.3](https://github.com/spapas/tiny-tube/compare/v1.0.3...v1.1.0)

## v1.0.3

- Added natural title sorting to the library, locked lists and API, so Lesson 2 sorts before Lesson 10.

## v1.0.2

- Switched to extensible go-i18n catalogs with English as the source and fallback. New languages can be added through a catalog file, with locale-aware numbers and plural forms.

## v1.0.1

- Added Greek and English interface localization and a language selector that remembers the viewer's choice.

## v1.0

- Published verified server and CLI archives for Linux, Windows and macOS on amd64 and arm64, with SHA-256 checksums.
