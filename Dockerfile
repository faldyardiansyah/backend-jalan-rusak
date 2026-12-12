FROM golang:1.25-alpine AS builder

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags="-s -w" -o /out/roadis-api .

FROM alpine:3.21

RUN apk add --no-cache ca-certificates tzdata \
    && adduser -D -u 10001 appuser \
    && mkdir -p /app/uploads \
    && chown -R appuser:appuser /app/uploads

ENV TZ=Asia/Jakarta
WORKDIR /app

COPY --from=builder /out/roadis-api /app/roadis-api
COPY --from=builder /src/data /app/data

USER appuser
EXPOSE 8080

CMD ["/app/roadis-api"]
