# Two-stage build: static Go binary on a distroless, non-root base.
FROM golang:1.27-alpine AS build
WORKDIR /src
COPY app/go.mod app/go.sum ./
RUN go mod download
COPY app/ ./
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/progressive-delivery-platform .

FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=build /out/progressive-delivery-platform /progressive-delivery-platform
EXPOSE 8080
# Numeric UID so the kubelet can enforce runAsNonRoot.
USER 65532:65532
ENTRYPOINT ["/progressive-delivery-platform"]
