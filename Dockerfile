# syntax=docker/dockerfile:1

# ---- build ----
FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
ARG TARGETOS TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath \
    -ldflags "-s -w -X main.version=${VERSION}" \
    -o /out/ecoflow-monitor ./cmd/ecoflow-monitor

# ---- runtime ----
FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /app
COPY --from=build /out/ecoflow-monitor /usr/local/bin/ecoflow-monitor
# Provide config via a mounted volume or bake your own image FROM this one.
# Secrets come from environment variables (EF_EMAIL, EF_PASSWORD, ...).
EXPOSE 8080
USER nonroot:nonroot
ENTRYPOINT ["/usr/local/bin/ecoflow-monitor"]
CMD ["--config", "/app/config.yaml"]
