FROM golang:1.26-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=secret,id=go_build_ca \
    if [ -s /run/secrets/go_build_ca ]; then export SSL_CERT_FILE=/run/secrets/go_build_ca; fi; \
    go mod download && go mod verify
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 go build -mod=readonly -trimpath -ldflags="-s -w" -o /out/ ./cmd/server ./cmd/migrate ./cmd/seed

FROM alpine:3.23
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
WORKDIR /app
COPY --from=build /out/ /app/
COPY --chmod=0444 migrations/*.sql ./migrations/
RUN chmod 0555 /app/migrations
ENV APP_ENV=production PORT=8080
EXPOSE 8080
USER 65532:65532
CMD ["/bin/sh", "-c", "/app/migrate up && exec /app/server"]
