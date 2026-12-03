# Scale-to-zero Lifecycle Controller image.
FROM golang:1.27-bookworm AS builder

WORKDIR /src
COPY go.mod ./
RUN go mod download

COPY . ./
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o /out/controller ./cmd/controller

FROM --platform=linux/amd64 debian:bookworm-slim

RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates \
    && rm -rf /var/lib/apt/lists/* \
    && mkdir -p /data

COPY --from=builder /out/controller /usr/local/bin/controller

ENV PORT=8080 \
    CONTROLLER_DATA_DIR=/data

EXPOSE 8080

ENTRYPOINT ["/usr/local/bin/controller"]
