# syntax=docker/dockerfile:1

FROM golang:1.27.5-bookworm@sha256:d545147393d9f53226bb60624f0f53a6173493c9d3eb456ec800e15b9152036e AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o /out/tiny-tube .

FROM debian:bookworm-slim@sha256:8fc23199a66929a35c183c2592c022cd5a99f07fd512fc0e1b9cee4b7329fe2c
RUN apt-get update \
  && apt-get install --no-install-recommends -y ffmpeg ca-certificates curl \
  && rm -rf /var/lib/apt/lists/* \
  && useradd --system --user-group --no-create-home --shell /usr/sbin/nologin tiny-tube \
  && mkdir -p /data && chown tiny-tube:tiny-tube /data
COPY --from=build /out/tiny-tube /usr/local/bin/tiny-tube
USER tiny-tube
ENV VIDEO_DIR=/data
ENV ADDR=0.0.0.0:8081
EXPOSE 8081
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
  CMD curl --fail --silent http://127.0.0.1:8081/readyz || exit 1
ENTRYPOINT ["/usr/local/bin/tiny-tube"]
