# syntax=docker/dockerfile:1

FROM golang:1.24 AS builder
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .
ENV CGO_ENABLED=0
ENV GOOS=linux
ENV GOARCH=amd64
RUN go build -o /out/vaultflow-backend ./cmd/

FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /app
COPY --from=builder /out/vaultflow-backend /app/vaultflow-backend
COPY config.yaml /app/config.yaml
EXPOSE 8080
ENTRYPOINT ["/app/vaultflow-backend"]
