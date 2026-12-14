# Fallback for the Coolify database resource, if it accepts neither `--user root` nor a PGDATA variable
# (docs/deploy.md, step 2): the same TimescaleDB image, with the volume's mount point owned by postgres
# and PGDATA inside it. Build and push it to the project's registry, then use it as the resource's image:
#   docker build -f deploy/db.Dockerfile -t registry.gitlab.com/<group>/ronda/db:pg17.12-ts2.32.3 deploy
FROM timescale/timescaledb-ha:pg17.12-ts2.32.3-r638.1@sha256:92e315f96bfcaa0cf2a9d59040c92529fb7960d457a6485b6e9df7b45a72de14
USER root
RUN mkdir -p /var/lib/postgresql/data && chown postgres:postgres /var/lib/postgresql/data
USER postgres
ENV PGDATA=/var/lib/postgresql/data/pgdata
