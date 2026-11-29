# mesh-demo: one static Go binary on a distroless, non-root base.
# BASE_IMAGE is overridable only so CI can prove the Trivy gate fails on
# a known-vulnerable base (workflow_dispatch input); such builds are never
# pushed.
ARG BASE_IMAGE=gcr.io/distroless/static-debian13:nonroot

FROM golang:1.27-alpine AS build
WORKDIR /src
COPY app/go.mod ./
RUN go mod download
COPY app/ ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /out/mesh-demo .

FROM ${BASE_IMAGE}
COPY --from=build /out/mesh-demo /mesh-demo
EXPOSE 8080
USER 65532:65532
ENTRYPOINT ["/mesh-demo"]
CMD ["serve"]
