#!/bin/sh
# Writes the PgBouncer auth file from the environment (never from git)
# and starts PgBouncer with the repo's pgbouncer.ini.
set -eu
umask 077
mkdir -p /tmp/pgbouncer
printf '"acp_app" "%s"\n"acp_platform" "%s"\n' "$ACP_APP_PASSWORD" "$ACP_PLATFORM_PASSWORD" > /tmp/pgbouncer/userlist.txt
exec /usr/bin/pgbouncer /etc/pgbouncer/pgbouncer.ini
