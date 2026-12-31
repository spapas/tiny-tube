# Docker deployment (optional)

The binary, systemd and Nginx paths stay supported. This is an
alternative for anyone preferring containers.

The image builds the single Go binary (`CGO_ENABLED=0`) on the
digest-pinned `golang:1.27.5-bookworm` and runs it on the digest-pinned
`debian:bookworm-slim` with FFmpeg installed, so HLS conversion and
posters work without extra setup. Metadata stays in SQLite under `VIDEO_DIR`; video files stay on
disk. Run one container per video directory.

## Published image

Version tags also publish `ghcr.io/spapas/tiny-tube` for
`linux/amd64` and `linux/arm64`, tagged `x.y.z`, `x.y`, `x` and
`latest`. To run the published image instead of building locally,
replace the Compose `build: .` service with:

```yaml
services:
  tiny-tube:
    image: ghcr.io/spapas/tiny-tube:2
```

then `docker compose up -d` as below.

## Run with Compose

1. Copy `.env.example` to `.env` and set `ADMIN_PASS` (12+ characters,
   not `changeme`). Keep `.env` private.
2. Start:
```sh
docker compose up --build -d
curl --fail http://127.0.0.1:8081/readyz
```

Compose reads `.env`, then overrides `ADDR=0.0.0.0:8081` and
`VIDEO_DIR=/data` so the container listens correctly and stores data in
the `tiny-tube-data` volume. The published port stays loopback-only.
For LAN access, change the `ports` entry explicitly.

## Configuration notes

- First boot creates `ADMIN_USER` from `.env` when the user table is
  empty; afterwards manage users at `/admin`.
- `DB_PATH` defaults to `<VIDEO_DIR>/tiny-tube.db`, which is inside the
  volume. Keep it there unless you mount a second volume for it.
- `BACKUP_DIR`, when set, must be outside `VIDEO_DIR`; mount it as an
  extra volume.
- `METRICS_ADDR` is not published by default. Bind it to loopback if
  enabled.
- Uploads use `MAX_UPLOAD_BYTES` (default 2 GiB). The container has no
  proxy cap to keep in sync.
- For HTTPS, terminate TLS at a reverse proxy and set
  `COOKIE_SECURE=true`.

## Upgrade and backup

Pull the source at the target release, then rebuild and restart:

```sh
docker compose build
docker compose up -d
curl --fail http://127.0.0.1:8081/readyz
```

Data lives in the named volume. Back it up with the stopped-backup
procedure in `docs/OPERATIONS.md#backup-and-restore`, copying the volume
contents plus `.env` instead of the host `videos/` directory.
