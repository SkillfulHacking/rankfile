# Build from the repo root:  docker build -f relay/Dockerfile -t rankfile-relay .
FROM node:22-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM golang:1.24-alpine AS relay
WORKDIR /src/relay
COPY relay/ ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /rankfile-relay . && mkdir -p /data

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=relay /rankfile-relay /rankfile-relay
COPY --from=web /src/web/dist /web
COPY --from=relay --chown=65532:65532 /data /data
ENV RANKFILE_ADDR=:8080 RANKFILE_DATA=/data/rankfile.json RANKFILE_WEB_DIR=/web
VOLUME /data
EXPOSE 8080
USER nonroot
ENTRYPOINT ["/rankfile-relay"]
