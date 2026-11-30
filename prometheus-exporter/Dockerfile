# syntax=docker/dockerfile:1
#
# The exporter module uses the switchkit module of the parent directory
# (`replace ... => ../`), so build with the root of the repository as context:
#
#   docker build -f prometheus-exporter/Dockerfile -t switchkit-exporter .
#
FROM golang:1.26-alpine AS builder

WORKDIR /src
COPY . .
WORKDIR /src/prometheus-exporter
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/switchkit-exporter .

FROM alpine:3.20

RUN apk add --no-cache ca-certificates && adduser -D -u 10001 exporter
COPY --from=builder /out/switchkit-exporter /usr/bin/switchkit-exporter

USER exporter
EXPOSE 9435
ENTRYPOINT ["/usr/bin/switchkit-exporter"]
CMD ["-config", "/etc/switchkit-exporter.yaml"]
