# Agent Control Plane: control-plane (API + gateway + jobs) and the
# agent simulator in one small image. Static binaries on distroless,
# non-root, read-only-rootfs friendly.
FROM golang:1.27-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /out/control-plane ./cmd/control-plane \
 && CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /out/agent-sim ./cmd/agent-sim

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/control-plane /out/agent-sim /usr/local/bin/
USER 65532:65532
EXPOSE 8080 9090
ENTRYPOINT ["/usr/local/bin/control-plane"]
CMD ["serve"]
