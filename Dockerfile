FROM golang:1.26.10-alpine AS builder
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o /out/zeno-node ./cmd/zeno-node

FROM alpine:3.21 AS node
WORKDIR /app
COPY --from=builder /out/zeno-node /usr/local/bin/zeno-node
EXPOSE 6379 6380
ENTRYPOINT ["zeno-node"]
