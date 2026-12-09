# Fallback for the Coolify database resource, if it accepts neither `--user root` nor a PGDATA variable
# (docs/deploy.md, step 2): the same TimescaleDB image, with the volume's mount point owned by postgres
# and PGDATA inside it. Build and push it to the project's registry, then use it as the resource's image:
#   docker build -f deploy/db.Dockerfile -t registry.gitlab.com/<group>/ronda/db:pg17.12-ts2.32.2 deploy
FROM timescale/timescaledb-ha:pg17.12-ts2.32.2-r634.1
USER root
RUN mkdir -p /var/lib/postgresql/data && chown postgres:postgres /var/lib/postgresql/data
USER postgres
ENV PGDATA=/var/lib/postgresql/data/pgdata
