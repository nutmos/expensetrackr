# expensetrackr server image (docs/getting-started.md "Run with Docker Compose").
#
#   docker compose up -d --build --wait     server + Postgres (compose.yaml)
#   docker build -t expensetrackr .         just the image
#
# The server needs a Postgres URL in EXPENSE_DATABASE_URL; compose.yaml sets
# it. Pure Go (CGO off), so the final image is a small Alpine with only the
# binary, CA certificates (Frankfurter is HTTPS) and wget for the health check.

# Base images are pinned by digest; Dependabot updates the tag and digest
# together.
#
# The build stage runs on the build machine's own platform and cross-compiles
# for the target (TARGETOS/TARGETARCH, set by BuildKit), so a multi-platform
# build (.github/workflows/ci.yml: linux/amd64 + linux/arm64)
# compiles natively instead of under emulation.
FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS build
ARG TARGETOS TARGETARCH
WORKDIR /src
ENV CGO_ENABLED=0 GOTOOLCHAIN=local
# Dependencies first, so code changes don't re-download modules.
COPY go.mod go.sum ./
RUN go mod download
COPY Makefile ./
COPY cmd ./cmd
COPY pkg ./pkg
# The web page's scripts (TypeScript), bundled with esbuild (a Go tool).
RUN apk add --no-cache make && make web
# The commit being built, reported by GET /api/readyz. .git is not in the build
# context, so it has to be passed in: --build-arg REVISION=$(git rev-parse HEAD).
# Declared this late so that a new commit doesn't rebuild the layers above.
ARG REVISION=""
RUN GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w -X main.revision=$REVISION" -o /out/expense-server ./cmd/server \
 && GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /out/expense-mcp ./cmd/mcp

FROM alpine:3.22@sha256:49340b346798875b5592e5d420241f2f9cfba5f47e62ebb1446a1b34734e898f
RUN apk add --no-cache ca-certificates \
 && adduser -D -H -u 10001 expense
COPY --from=build /out/expense-server /usr/local/bin/expense-server
# MCP server for LLM clients (docs/mcp.md): docker run -i --entrypoint /usr/local/bin/expense-mcp ...
COPY --from=build /out/expense-mcp /usr/local/bin/expense-mcp
USER expense
# Inside the container the server must listen on every interface; compose
# publishes it on 127.0.0.1 only. GIN_MODE=release silences debug output.
ENV EXPENSE_ADDR=0.0.0.0:8080 \
    GIN_MODE=release
EXPOSE 8080
HEALTHCHECK --interval=5s --timeout=3s --start-period=10s --retries=12 \
  CMD wget -q -O /dev/null http://127.0.0.1:8080/api/healthz || exit 1
ENTRYPOINT ["/usr/local/bin/expense-server"]
