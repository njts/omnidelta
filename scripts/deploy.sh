#!/usr/bin/env bash
# Build the web app and the Linux binary that embeds it, push the binary to
# the main Sprite and (re)create the service that serves it on port 8080.
set -euo pipefail

SPRITE="${SPRITE:-omnidelta-main}"
APP=/home/sprite/omnidelta
cd "$(dirname "$0")/.."

# A restart marks a fix in progress as failed, so unless FORCE=1 the deploy
# waits for drafting to finish. Checks and source searches pick up where
# they stopped at the next start, so they only get a note.
if [ "${FORCE:-0}" != 1 ]; then
  BUSY="$(sprite exec --no-stdin -s "$SPRITE" -- curl -fsS localhost:8080/api/health 2>/dev/null |
    python3 -c 'import json,sys; print(", ".join(json.load(sys.stdin).get("busy") or []))' 2>/dev/null || true)"
  case "$BUSY" in
  *"drafting fixes"*)
    echo "not deployed: a fix is being drafted ($BUSY). Wait for it to finish, or run with FORCE=1." >&2
    exit 1
    ;;
  ?*) echo "note: the restart stops work that resumes at start ($BUSY)" ;;
  esac
fi

[ -d web/node_modules ] || (cd web && npm ci)
(cd web && npm run build)
if [ ! -f internal/ui/dist/index.html ]; then
  echo "the web build left no internal/ui/dist/index.html" >&2
  exit 1
fi

VERSION="$(git describe --always --dirty 2>/dev/null || echo dev)"
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath \
  -ldflags "-s -w -X main.version=$VERSION" -o bin/omnidelta-linux-amd64 ./cmd/omnidelta

sprite exec --no-stdin -s "$SPRITE" -- mkdir -p "$APP/bin" "$APP/data"
sprite file push -p bin/omnidelta-linux-amd64 "$SPRITE:$APP/bin/omnidelta.new" >/dev/null

# Recreate the service on every deploy so changed arguments take effect.
sprite exec --no-stdin -s "$SPRITE" -- bash -c "
set -e
chmod 755 $APP/bin/omnidelta.new
mv $APP/bin/omnidelta.new $APP/bin/omnidelta
if sprite-env services get omnidelta >/dev/null 2>&1; then
  sprite-env services delete omnidelta >/dev/null
fi
sprite-env services create omnidelta --cmd $APP/bin/omnidelta \
  --args serve,-addr,:8080,-data,$APP/data \
  --env DISABLE_AUTOUPDATER=1,CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1 \
  --dir $APP --http-port 8080 --no-stream >/dev/null
for i in 1 2 3 4 5 6 7 8 9 10; do
  if curl -fsS localhost:8080/healthz >/dev/null 2>&1; then echo 'healthz: ok'; exit 0; fi
  sleep 1
done
echo 'healthz: no answer after 10s'; tail -n 20 /.sprite/logs/services/omnidelta.log; exit 1
"
echo "deployed $VERSION to $SPRITE"
