FROM --platform=$BUILDPLATFORM golang:1.27 AS build
WORKDIR /src
COPY . .
ARG TARGETOS TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /errors . && mkdir /data

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /errors /errors
# Owned by the user it runs as, so that an empty volume mounted here starts out writable.
COPY --from=build --chown=nonroot:nonroot /data /data
VOLUME /data
ENTRYPOINT ["/errors"]
