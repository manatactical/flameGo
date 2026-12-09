FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
ARG TARGETOS TARGETARCH TARGETVARIANT
ARG VERSION=dev
WORKDIR /src
COPY . .
RUN apk add --no-cache ca-certificates \
 && mkdir -p /out/data && chown 65532:65532 /out/data \
 && CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH GOARM=${TARGETVARIANT#v} \
    go build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o /out/flame .

# One-shot Flame 2 -> 3 importer, built with: docker build --target migrate -t pawelmalak/flame:migrate .
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS migrate-build
ARG TARGETOS TARGETARCH TARGETVARIANT
WORKDIR /src
COPY . .
RUN cd cmd/flame-migrate \
 && CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH GOARM=${TARGETVARIANT#v} \
    go build -trimpath -ldflags "-s -w" -o /out/flame-migrate .

FROM scratch AS migrate
COPY --from=migrate-build /out/flame-migrate /flame-migrate
# Root on purpose: it chowns the data dir to 65532 for the main image.
ENV DATA_DIR=/app/data
ENTRYPOINT ["/flame-migrate"]

FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /out/flame /flame
COPY --from=build --chown=65532:65532 /out/data /app/data
USER 65532:65532
ENV DATA_DIR=/app/data PORT=5005
EXPOSE 5005
VOLUME /app/data
HEALTHCHECK CMD ["/flame","healthcheck"]
ENTRYPOINT ["/flame"]
