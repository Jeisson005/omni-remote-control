# Web panel (Angular + PrimeNG) -> web/dist/browser, embedded in the binary
FROM node:24-alpine AS web
WORKDIR /web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npx ng build

FROM golang:1.26-alpine AS builder

WORKDIR /src

COPY go.mod go.sum* ./
RUN go mod download

COPY . .
COPY --from=web /web/dist ./web/dist
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-w -s" -o /bin/omni-server cmd/server/main.go

FROM alpine:3.22

RUN apk --no-cache add ca-certificates tzdata

WORKDIR /app
COPY --from=builder /bin/omni-server /app/omni-server

EXPOSE 8090

RUN adduser -D -H -u 10001 omni
USER omni
ENTRYPOINT ["/app/omni-server"]
