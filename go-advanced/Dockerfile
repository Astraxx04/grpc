# syntax=docker/dockerfile:1

# ---- build stage ----
FROM golang:1.26-alpine AS build

WORKDIR /src

# Cache module downloads separately from the source tree
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download

COPY . .

# SERVICE selects which cmd/ binary to build (inventory-service | order-service)
ARG SERVICE
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" \
        -o /out/service ./cmd/${SERVICE}

# ---- runtime stage ----
FROM alpine:3.22

RUN adduser -D -u 10001 app
WORKDIR /app

COPY --from=build /out/service /app/service

USER app
ENTRYPOINT ["/app/service"]
