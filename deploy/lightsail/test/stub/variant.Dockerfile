# One version of the stub app (see Dockerfile).
ARG BASE
FROM ${BASE}
ARG N SCHEMA=15 BAD=0 SLOW=0
ENV N=$N SCHEMA=$SCHEMA BAD=$BAD SLOW=$SLOW
LABEL org.opencontainers.image.revision=commit$N
