# One image, several commands. Default is ingest-bridge.
# fleet-api:  --build-arg PKG=./fleet-api/cmd
# dlq-replay: --build-arg PKG=./tools/dlqreplay/cmd
FROM golang:1.22.2-bookworm AS build
ARG PKG=./ingest-bridge/cmd
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/lab ${PKG}

FROM debian:bookworm-slim
RUN useradd --system --uid 10001 lab
COPY --from=build /out/lab /usr/local/bin/lab
COPY contracts/schemas /schemas
ENV SCHEMA_DIR=/schemas
USER lab
ENTRYPOINT ["/usr/local/bin/lab"]
