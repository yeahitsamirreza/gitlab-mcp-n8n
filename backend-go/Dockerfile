FROM golang:alpine AS builder
WORKDIR /src
COPY go.mod ./
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -o /out/chatops-api .

FROM alpine:3.21
RUN apk add --no-cache ca-certificates
WORKDIR /app
COPY --from=builder /out/chatops-api /app/chatops-api
EXPOSE 8080
USER nobody
CMD ["/app/chatops-api"]
