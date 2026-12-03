#!/bin/sh
# Runs once on an empty data directory (docker-entrypoint-initdb.d): the app role without owner rights, so
# row-level security applies to it. The owner role "teamguess" (POSTGRES_USER) runs migrations and platform jobs.
set -e
psql -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" <<SQL
CREATE ROLE teamguess_app LOGIN PASSWORD '${APP_DB_PASSWORD}';
GRANT CONNECT ON DATABASE $POSTGRES_DB TO teamguess_app;
SQL
