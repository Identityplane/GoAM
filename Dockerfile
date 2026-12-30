# Build stage
FROM --platform=$BUILDPLATFORM golang:1.24.2 AS builder
ARG TARGETOS
ARG TARGETARCH

ENV CGO_ENABLED=0

WORKDIR /app

COPY go.mod go.sum ./
RUN go mod download

RUN go install github.com/swaggo/swag/cmd/swag@v1.16.4

COPY . .
RUN swag init -g cmd/main.go -o internal/web/swagger-ui --parseInternal

# Explicitly declare ARG again to be safe
ARG TARGETARCH
RUN GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -o goam ./cmd

# Final image
FROM alpine

WORKDIR /app

COPY --from=builder /app/goam .
COPY --from=builder /app/config ./config

ENV GOAM_REALM_CONFIGURATION_FOLDER=/app/config
CMD ["./goam"]