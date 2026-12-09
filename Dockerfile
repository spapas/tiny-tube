# syntax=docker/dockerfile:1

FROM golang:1.27.4-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o /out/tiny-tube .

FROM debian:bookworm-slim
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
