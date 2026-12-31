# Stands in for the server image in deploy-test.sh: a few lines of shell that
# "migrate" the database and answer on :8080. FROM scratch with Postgres's
# files copied in, so that it has psql without inheriting its VOLUME.
ARG PG_IMAGE
FROM ${PG_IMAGE} AS pg
# Dependabot tracks this tag. Keep CADDY_IMAGE in deploy.sh in sync.
FROM caddy:2.10.2-alpine AS caddy
FROM scratch
COPY --from=pg / /
COPY --from=caddy /usr/bin/caddy /usr/bin/caddy
COPY app.sh /app.sh
ENV PATH=/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
STOPSIGNAL SIGKILL
HEALTHCHECK --interval=1s --timeout=2s --retries=3 CMD wget -q -O /dev/null http://127.0.0.1:8080/api/healthz
CMD ["sh", "/app.sh"]
