#!/bin/sh
# Pencadangan harian SQLite lewat kontainer sqlite sekali pakai (tidak perlu
# memasang sqlite3 di host). Dipanggil dari cron pengguna, lihat crontab -l.
set -eu
BACKUP_DIR="$HOME/projects/selarest-wellbeing/backup"
BACKUP_FILE="app-$(date +%F).db"
mkdir -p "$BACKUP_DIR"

docker run --rm \
  -v selarest_core-data:/data:ro \
  -v "$BACKUP_DIR":/backup \
  alpine:3 sh -c "apk add --no-cache sqlite >/dev/null 2>&1 && sqlite3 /data/app.db '.backup /backup/$BACKUP_FILE'"

find "$BACKUP_DIR" -name 'app-*.db' -mtime +7 -delete
ls -la "$BACKUP_DIR"
