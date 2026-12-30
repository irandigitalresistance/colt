FROM golang:1.26-bookworm@sha256:d82c8c8dab5c865232fec0667bc1d1e7796800739ec1cac0c9ba88dd744adeb0 AS build
WORKDIR /src
COPY go.mod go.sum ./
COPY client/cli ./client/cli
COPY server/cli ./server/cli
COPY internal ./internal
COPY methods ./methods
RUN CGO_ENABLED=0 go build -tags with_gvisor,with_quic -trimpath -buildvcs=false -o /out/colt-server ./server/cli && \
    CGO_ENABLED=0 go build -tags with_gvisor,with_quic -trimpath -buildvcs=false -o /out/colt-client ./client/cli

FROM debian:bookworm-slim@sha256:8fc23199a66929a35c183c2592c022cd5a99f07fd512fc0e1b9cee4b7329fe2c AS vpn
RUN apt-get update && apt-get install -y --no-install-recommends iproute2 nftables wireguard-tools && \
    rm -rf /var/lib/apt/lists/* && install -d -m 0700 /state
COPY --from=build /out/colt-server /usr/local/bin/
ENTRYPOINT ["/usr/local/bin/colt-server"]
CMD ["vpn", "--help"]

FROM debian:bookworm-slim@sha256:8fc23199a66929a35c183c2592c022cd5a99f07fd512fc0e1b9cee4b7329fe2c
RUN install -d -o 65532 -g 65532 -m 0700 /state /profiles
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /out/colt-server /out/colt-client /usr/local/bin/
USER 65532:65532
ENTRYPOINT ["/usr/local/bin/colt-server"]
CMD ["--help"]
