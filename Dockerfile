# syntax=docker/dockerfile:1
#
# OwnMail as one container: the mail service and its administration.
#
#   docker build -t ownmail .
#   docker run -v ownmail-data:/data -e OWNMAIL_HOSTNAME=mail.example.com \
#     -p 25:25 -p 465:465 -p 587:587 -p 993:993 -p 4190:4190 -p 8080:8080 ownmail
#
# The web interface is built in when web/package.json exists; without it
# the binary is built without the webui tag (the API works, / shows a short
# note). Build stages run on the build machine and cross-compile, so a
# multi-arch build only emulates the few commands of the last stage.

# Raise together: GO_IMAGE with toolchain in go.mod (CI tests with that
# Go), NODE_IMAGE's major version with node-version in ci.yml.
ARG GO_IMAGE=golang:1.26-alpine@sha256:ecb67f987aa1a57794c91d19ade7ae0209f2f0f5496aaef9e6ae85ddf92d02ab
ARG NODE_IMAGE=node:26-alpine@sha256:6bd9ab43c0ec0190ca7b2d193906cb8b7edf6e7f4afa43ddeccd6452710bffb5
ARG RUNTIME_IMAGE=alpine:3.24@sha256:f59abe656b692d901e184be3445e084786602108599d2a51d229c0f5a48c71bf

# --- web interface (only if there is one) -----------------------------------
FROM --platform=$BUILDPLATFORM ${NODE_IMAGE} AS web
WORKDIR /src
# web/ may not exist yet. COPY fails when nothing matches, so go.mod comes
# along to keep it valid and is removed again; "we[b]" matches the folder
# web and nothing else. The build below looks for web/package.json; the
# result is left in /out (empty without a web UI).
COPY go.mod we[b] ./web/
RUN --mount=type=cache,target=/root/.npm \
    rm -f web/go.mod; mkdir -p /out internal/webui; \
    if [ ! -f web/package.json ]; then \
        echo "no web/package.json: building without the web interface"; exit 0; \
    fi; \
    set -e; \
    cd web; npm ci --no-audit --no-fund; npm run build; cd ..; \
    if [ -f internal/webui/dist/index.html ]; then cp -a internal/webui/dist/. /out/; \
    elif [ -f web/dist/index.html ]; then cp -a web/dist/. /out/; \
    else echo "the web build left no index.html in internal/webui/dist or web/dist" >&2; exit 1; fi

# --- binary -------------------------------------------------------------------
FROM --platform=$BUILDPLATFORM ${GO_IMAGE} AS build
ARG TARGETOS TARGETARCH
ARG VERSION=dev
# Extra Go build tags. Only for end-to-end tests (e2etest lets the update
# check and the updater use a fake release list and registry); releases
# are built without.
ARG GO_TAGS=
# Where anonymous error reports go (internal/errorreports), set for releases
# only; empty builds never offer them.
ARG ERROR_REPORTS_DSN=
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
COPY --from=web /out/ internal/webui/dist/
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    set -e; tags="$GO_TAGS"; \
    if [ -f internal/webui/dist/index.html ]; then tags="${tags:+$tags,}webui"; fi; \
    echo "building ownmail ${VERSION} for ${TARGETOS}/${TARGETARCH} (tags: ${tags:-none})"; \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
        go build -trimpath -tags "$tags" -ldflags "-s -w -X main.version=${VERSION} -X github.com/ownlabs-dev/ownmail/internal/errorreports.DSN=${ERROR_REPORTS_DSN}" \
        -o /out/ownmail ./cmd/ownmail

# --- runtime --------------------------------------------------------------------
FROM ${RUNTIME_IMAGE}
ARG VERSION=dev
ARG REVISION=
LABEL org.opencontainers.image.title="OwnMail" \
      org.opencontainers.image.description="Self-hosted mail server: SMTP, IMAP, filters, calendars and contacts in one process" \
      org.opencontainers.image.source="https://github.com/ownlabs-dev/ownmail" \
      org.opencontainers.image.url="https://github.com/ownlabs-dev/ownmail" \
      org.opencontainers.image.licenses="AGPL-3.0-only" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${REVISION}"

# /updates is the volume OwnMail shares with the update container
# (docker-compose.yml): OwnMail's user owns it, group root with setgid, so
# the update container's root reaches it without any capability.
# ca-certificates: ACME and TLS to other mail servers; tzdata: dates in
# mail; jq and openssl: ownmail-traefik-certs (the Coolify certificate
# helper, which checks what it copies).
# The binary gets CAP_NET_BIND_SERVICE as a file capability so the
# non-root user can bind ports 25, 465, 587, 993 and 4190 even where the
# runtime does not open low ports to everyone (Docker does, Podman,
# Kubernetes and host networking do not).
COPY --from=build /out/ownmail /usr/local/bin/ownmail
COPY deploy/coolify/traefik-certs.sh /usr/local/bin/ownmail-traefik-certs
RUN set -e; \
    apk add --no-cache ca-certificates tzdata jq openssl; \
    apk add --no-cache --virtual .setcap libcap-setcap; \
    setcap cap_net_bind_service=+ep /usr/local/bin/ownmail; \
    apk del --no-cache .setcap; \
    addgroup -S -g 10001 ownmail; \
    adduser -S -D -H -u 10001 -G ownmail -h /data -s /sbin/nologin ownmail; \
    mkdir -p /data /certs /updates; chown ownmail:ownmail /data; chmod 0700 /data; chmod 0755 /certs; \
    chown ownmail:root /updates; chmod 2770 /updates; \
    chmod 0755 /usr/local/bin/ownmail-traefik-certs

ENV OWNMAIL_DATA=/data
VOLUME /data
# 25 SMTP, 465/587 submission, 993 IMAPS, 4190 ManageSieve, 8080 web and
# API (plain HTTP, for the reverse proxy).
EXPOSE 25 465 587 993 4190 8080
USER 10001:10001
# Checks the web listener (port from OWNMAIL_LISTEN, default 8080); the
# mail service runs in the same process and stops it when it fails.
# start-interval: checked every 5 s while starting, so an update knows
# soon whether the new version runs.
HEALTHCHECK --interval=30s --timeout=5s --start-period=30s --start-interval=5s --retries=3 \
    CMD wget -q -O /dev/null "http://127.0.0.1:$(l=${OWNMAIL_LISTEN:-:8080}; echo ${l##*:})/api/setup" || exit 1
ENTRYPOINT ["/usr/local/bin/ownmail"]
CMD ["serve"]
