# Build stage
FROM golang:1.26.12-alpine AS builder
WORKDIR /app
COPY . .
RUN go build -o main cmd/server/main.go
RUN apk add curl
RUN curl -L https://github.com/golang-migrate/migrate/releases/download/v4.17.0/migrate.linux-amd64.tar.gz | tar xvz

# Run stage
FROM alpine:3.23
RUN apk add --no-cache tzdata
WORKDIR /app
COPY --from=builder /app/main .
COPY --from=builder /app/migrate ./migrate
COPY start.sh .
COPY wait-for.sh .
COPY db/migration ./migration

# Configuration comes only from the environment (env_file / secrets). No
# app.env is baked in: an image must be safe to push to a registry.
ENV GIN_MODE=release

# Unprivileged user: a bug in the API must not run as root in the container.
RUN chmod +x /app/start.sh /app/wait-for.sh \
    && adduser -D -u 10001 app \
    && mkdir -p /app/uploads/profile /app/uploads/qrcodes /app/firmware \
    && chown -R app:app /app
USER app

EXPOSE 8080
# Lets docker (and anything reading its health) restart a hung process.
HEALTHCHECK --interval=30s --timeout=3s --start-period=20s --retries=3 \
    CMD wget -qO- http://127.0.0.1:8080/healthz >/dev/null || exit 1
CMD [ "/app/main" ]
ENTRYPOINT [ "/app/start.sh" ]
