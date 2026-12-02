# syntax=docker/dockerfile:1

FROM golang:1.27.2-alpine AS build
WORKDIR /src
COPY go.mod ./
COPY cmd/ ./cmd/
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" \
    -o /out/nimbus-operator ./cmd/nimbus-operator

FROM alpine:3.24
RUN apk upgrade --no-cache && \
    apk add --no-cache ca-certificates && \
    adduser -D -u 10001 nimbus
COPY --from=build /out/nimbus-operator /usr/local/bin/nimbus-operator
USER 10001
ENTRYPOINT ["/usr/local/bin/nimbus-operator"]
