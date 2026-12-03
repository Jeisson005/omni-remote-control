FROM golang:1.26-alpine AS builder

WORKDIR /src

COPY go.mod go.sum* ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-w -s" -o /bin/omni-server cmd/server/main.go

FROM alpine:3.22

RUN apk --no-cache add ca-certificates tzdata

WORKDIR /app
COPY --from=builder /bin/omni-server /app/omni-server

EXPOSE 8090

RUN adduser -D -H -u 10001 omni
USER omni
ENTRYPOINT ["/app/omni-server"]
