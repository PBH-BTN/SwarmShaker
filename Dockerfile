FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/swarmshaker ./cmd/swarmshaker

FROM alpine:3.23
RUN addgroup -S -g 10001 relay && adduser -S -D -H -G relay -u 10001 relay \
    && mkdir -p /app/data && chown relay:relay /app/data
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /out/swarmshaker /usr/local/bin/swarmshaker
WORKDIR /app
USER 10001:10001
EXPOSE 51413/tcp 51413/udp 8080/tcp 9100/tcp
ENTRYPOINT ["/usr/local/bin/swarmshaker"]
