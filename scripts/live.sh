#!/usr/bin/env bash
# Put this build on the public page's own Sprite and (re)create the service
# that serves the page. The Sprite holds no credentials; its URL stays as it
# is (private when created) until it is made public in Settings.
set -euo pipefail

LIVE="${LIVE_SPRITE:-omnidelta-live}"
MAIN="${SPRITE:-omnidelta-main}"
cd "$(dirname "$0")/.."

case "$LIVE" in
"$MAIN"*)
  echo "the public page's Sprite must not start with $MAIN: the connectors would reach it" >&2
  exit 1
  ;;
esac

[ -f bin/omnidelta-linux-amd64 ] || {
  echo "build the binary first: make deploy, or GOOS=linux GOARCH=amd64 go build -o bin/omnidelta-linux-amd64 ./cmd/omnidelta" >&2
  exit 1
}

if ! sprite list 2>/dev/null | grep -qx "$LIVE"; then
  echo "Creating the Sprite $LIVE."
  sprite create --skip-console "$LIVE" >/dev/null
fi

# The binary goes compressed: it is a third of the size on the wire.
gzip -9 -c bin/omnidelta-linux-amd64 >bin/omnidelta-linux-amd64.gz
sprite exec --no-stdin -s "$LIVE" -- mkdir -p /home/sprite/bin /home/sprite/live
sprite file push -p bin/omnidelta-linux-amd64.gz "$LIVE:/home/sprite/bin/omnidelta.new.gz" >/dev/null

sprite exec --no-stdin -s "$LIVE" -- bash -c "
set -e
gunzip -f /home/sprite/bin/omnidelta.new.gz
chmod 755 /home/sprite/bin/omnidelta.new
mv /home/sprite/bin/omnidelta.new /home/sprite/bin/omnidelta
if sprite-env services get omnidelta-live >/dev/null 2>&1; then
  sprite-env services delete omnidelta-live >/dev/null
fi
sprite-env services create omnidelta-live --cmd /home/sprite/bin/omnidelta \
  --args live,-addr,:8080,-dir,/home/sprite/live --dir /home/sprite --http-port 8080 --no-stream >/dev/null
for i in 1 2 3 4 5 6 7 8 9 10; do
  if curl -fsS localhost:8080/healthz >/dev/null 2>&1; then echo 'healthz: ok'; exit 0; fi
  sleep 1
done
echo 'healthz: no answer after 10s'; tail -n 20 /.sprite/logs/services/omnidelta-live.log; exit 1
"
echo "The public page runs on $LIVE."
