# Build context: device-registry/. Static binary on distroless nonroot.
FROM golang:1.27 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/device-registry ./cmd/device-registry

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/device-registry /usr/local/bin/device-registry
USER nonroot:nonroot
ENTRYPOINT ["/usr/local/bin/device-registry"]
CMD ["serve"]
