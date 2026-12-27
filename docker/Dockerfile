# horizon: a static Go binary on an empty image, UID 65532. The kubelet checks /healthz.
# Base images are pinned by digest; Dependabot proposes updates.

FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS build
ARG TARGETOS TARGETARCH TARGETVARIANT
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY *.go ./
COPY texts/ texts/
# GOARM from the variant (linux/arm/v7 -> 7); empty for other platforms
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH GOARM=${TARGETVARIANT#v} GOTOOLCHAIN=local go build -trimpath -buildvcs=false \
      -ldflags "-s -w -X main.version=$VERSION" -o /out/horizon . \
 && go version -m /out/horizon

FROM scratch
# Discord is reached over TLS
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=build /out/horizon /horizon
USER 65532:65532
ENTRYPOINT ["/horizon"]
