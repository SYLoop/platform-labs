# Two static Go binaries (feed-producer, decision-gate) on a distroless,
# non-root base. One image, two Deployments: each sets its command.
FROM golang:1.27-alpine AS build
WORKDIR /src
COPY app/go.mod app/go.sum ./
RUN go mod download
COPY app/ ./
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /out/ ./cmd/...

FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=build /out/feed-producer /out/decision-gate /
EXPOSE 8080
USER 65532:65532
ENTRYPOINT ["/decision-gate"]
