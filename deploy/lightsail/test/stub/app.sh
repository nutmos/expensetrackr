#!/bin/sh
# The stub server. N is what it answers with, SCHEMA the schema version it
# knows, BAD=1 makes it never healthy, SLOW delays the start.
set -eu
q() { psql "$EXPENSE_DATABASE_URL" -v ON_ERROR_STOP=1 -qtAX -c "$1"; }
q 'CREATE TABLE IF NOT EXISTS schema_migrations (version int PRIMARY KEY)'
v=$(q 'SELECT coalesce(max(version), 0) FROM schema_migrations')
# Like the real server: an older build refuses a newer schema.
[ "$v" -le "$SCHEMA" ] || { echo "schema $v is newer than $SCHEMA"; sleep 1; exit 1; }
if [ "$v" -eq 0 ]; then
  q "CREATE TABLE data (x text); INSERT INTO schema_migrations VALUES ($SCHEMA)"
elif [ "$v" -lt "$SCHEMA" ]; then
  # A migration the old version cannot live with: the data is gone.
  q "BEGIN; DELETE FROM data; INSERT INTO schema_migrations VALUES ($SCHEMA); COMMIT"
fi
sleep "$SLOW"
[ "$BAD" = 0 ] || exec sleep 9999
exec caddy respond --listen :8080 "ok$N"
