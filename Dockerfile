# Three stages: the panel (Node), the server binary (Go, with the panel embedded), the runtime (Alpine).

FROM node:24-alpine AS web
WORKDIR /web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM golang:1.27 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /web/dist web/dist
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /vectr ./cmd/vectr

FROM alpine:3.23
# mailcap provides /etc/mime.types; without it Go cannot map mov, mp4, zip ... to types.
# libheif-tools provides heif-dec, which decodes tiled HEIC/AVIF (phone photos) whole for conversion.
RUN apk add --no-cache ffmpeg libheif-tools ca-certificates tzdata mailcap su-exec \
	&& addgroup -S -g 10001 vectr \
	&& adduser -S -D -H -u 10001 -G vectr vectr
COPY --from=build /vectr /usr/local/bin/vectr
COPY --chmod=0755 scripts/docker-entrypoint.sh /usr/local/bin/docker-entrypoint.sh
# Starts as root only to chown /data, then runs vectr as the vectr user.
ENTRYPOINT ["docker-entrypoint.sh"]
CMD ["serve"]
