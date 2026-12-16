#!/bin/sh
# Pull the curriculum and load the Foundation course (DEPLOY.md, "The
# Foundation course"; spec 41). Safe to run any time: a package the API
# already has is left alone. MIN_STATUS=review loads lessons the owner has not
# marked final yet (staging only). BUILD_MARKER=1 also rebuilds the marker's
# image from the pulled checkout and restarts it (DEPLOY.md, "The marker").
set -eu
REPO=/opt/satmakon-curriculum
OUT=/opt/foundation
MIN_STATUS=${MIN_STATUS:-final}

cd /opt/makonbook-api
GIT_SSH_COMMAND="ssh -i /root/.ssh/curriculum" git -C "$REPO" pull --ff-only --quiet
if [ "${BUILD_MARKER:-0}" = 1 ]; then docker build -q -f "$REPO/tools/marker/Dockerfile" -t satmakon-marker:latest "$REPO"; docker compose --profile marker up -d marker; fi
mkdir -p "$OUT" && chmod 700 "$OUT"
python3 "$REPO/tools/export_course.py" --out "$OUT/course-package.json" --status "$MIN_STATUS"
chown -R 65532:65532 "$OUT"
docker compose run --rm -v "$OUT":/foundation:ro api foundation import /foundation/course-package.json --min-status "$MIN_STATUS"
