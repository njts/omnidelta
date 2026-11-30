#!/usr/bin/env bash
# Installs Omnidelta on a Sprite of your own, or updates it.
#
#   curl -fsSL https://raw.githubusercontent.com/njts/omnidelta/main/install.sh | bash
#
# It needs the sprite CLI, signed in. It creates the Sprite if there is none,
# puts the Omnidelta binary on it, stores your credentials in a folder only
# the service can read, and runs Omnidelta as a service behind the Sprite's
# private URL. Nothing is installed on your own machine.
#
# Settings, all optional (it asks for the credentials it is not given):
#   OMNIDELTA_SPRITE         the Sprite's name (omnidelta-main). Connectors are
#                            granted to Sprites by name prefix, so use this name
#                            as the prefix when you add them.
#   OMNIDELTA_VERSION        a release tag such as v0.1.0 (the latest release)
#   OMNIDELTA_BINARY         a linux/amd64 binary on this machine to install
#                            instead of downloading one
#   CLAUDE_CODE_OAUTH_TOKEN  a Claude subscription token, from `claude setup-token`
#   ANTHROPIC_API_KEY        or a Console API key: one of the two, never both
#   SPRITES_TOKEN            a Sprites token, so Omnidelta can create the worker
#                            Sprites that draft fixes and run tests (optional)
#   FLY_API_TOKEN            a Fly.io org deploy token, from `fly tokens create org`,
#                            so Omnidelta can deploy your apps (optional; it can
#                            also be added later in Settings)
#   OMNIDELTA_WAKER=1        also create a scheduled Fly Machine that wakes the
#                            Sprite every hour (needs the fly CLI, signed in)
#   OMNIDELTA_LIVE=1         also create the public page's own Sprite
#                            (OMNIDELTA_LIVE_SPRITE, default omnidelta-live)
set -euo pipefail

SPRITE="${OMNIDELTA_SPRITE:-omnidelta-main}"
VERSION="${OMNIDELTA_VERSION:-latest}"
REPO="njts/omnidelta"
APP=/home/sprite/omnidelta

say() { printf '%s\n' "$*"; }
fail() { printf 'install.sh: %s\n' "$*" >&2; exit 1; }
# Reads a secret from the terminal without showing it; empty when there is
# no terminal, as under a coding agent.
ask_secret() {
  local answer=""
  if { : >/dev/tty; } 2>/dev/null; then
    printf '%s' "$1" >/dev/tty
    IFS= read -rs answer </dev/tty || true
    printf '\n' >/dev/tty
  fi
  printf '%s' "$answer"
}
# Runs a command on the Sprite.
on_sprite() { sprite exec --no-stdin -s "$SPRITE" -- bash -c "$1"; }
# Writes stdin to a file in the Sprite's secrets folder, readable only by
# the service's user.
put_secret() { sprite exec --stdin -s "$SPRITE" -- bash -c "umask 077 && cat > $APP/secrets/$1"; }

# Puts the Omnidelta binary at a path on a Sprite: the release's binary, or,
# when the release has none to download, one built there from the source of
# that version. Sprites come with Go and Node, so nothing is installed.
fetch_binary() {
  local sprite="$1" dest="$2" url ref ver="$VERSION"
  if [ "$VERSION" = latest ]; then
    url="https://github.com/$REPO/releases/latest/download/omnidelta-linux-amd64"
    ref="refs/heads/main"
    ver="main"
  else
    url="https://github.com/$REPO/releases/download/$VERSION/omnidelta-linux-amd64"
    ref="refs/tags/$VERSION"
  fi
  say "Downloading Omnidelta ($VERSION)."
  if sprite exec --no-stdin -s "$sprite" -- bash -c "curl -fsSL --retry 2 -o '$dest' '$url'" 2>/dev/null; then
    return 0
  fi
  say "No release binary to download. Building it from source on the Sprite, which takes a minute or two."
  sprite exec --no-stdin -s "$sprite" -- bash -c "
set -e
src=\$(mktemp -d)
curl -fsSL 'https://github.com/$REPO/archive/$ref.tar.gz' | tar -xz --strip-components=1 -C \"\$src\"
echo 'Building the web app.'
(cd \"\$src/web\" && { npm ci --no-audit --no-fund >/dev/null 2>&1 || npm install --no-audit --no-fund >/dev/null 2>&1; } && npm run build >/dev/null 2>&1)
echo 'Building the binary.'
(cd \"\$src\" && CGO_ENABLED=0 go build -trimpath -ldflags '-s -w -X main.version=$ver' -o '$dest' ./cmd/omnidelta)
rm -rf \"\$src\"
"
}

command -v sprite >/dev/null || fail "the sprite CLI is needed: see https://sprites.dev, then run sprite login"
sprite list >/dev/null 2>&1 || fail "the sprite CLI is not signed in: run sprite login"

# 1. The Sprite.
if sprite list 2>/dev/null | grep -qx "$SPRITE"; then
  say "Using the Sprite $SPRITE."
else
  say "Creating the Sprite $SPRITE."
  sprite create --skip-console "$SPRITE" >/dev/null
fi
on_sprite "mkdir -p $APP/bin $APP/data $APP/secrets && chmod 700 $APP/secrets $APP/data"

# 2. The binary.
if [ -n "${OMNIDELTA_BINARY:-}" ]; then
  [ -f "$OMNIDELTA_BINARY" ] || fail "no file at $OMNIDELTA_BINARY"
  say "Installing $OMNIDELTA_BINARY."
  sprite file push -p "$OMNIDELTA_BINARY" "$SPRITE:$APP/bin/omnidelta.new" >/dev/null
else
  fetch_binary "$SPRITE" "$APP/bin/omnidelta.new"
fi
on_sprite "chmod 755 $APP/bin/omnidelta.new && mv $APP/bin/omnidelta.new $APP/bin/omnidelta"

# 3. The Claude credential: exactly one. An API key in the environment
# outranks a subscription token, so the other file is removed.
if [ -n "${CLAUDE_CODE_OAUTH_TOKEN:-}" ] && [ -n "${ANTHROPIC_API_KEY:-}" ]; then
  fail "set CLAUDE_CODE_OAUTH_TOKEN or ANTHROPIC_API_KEY, not both"
fi
TOKEN="${CLAUDE_CODE_OAUTH_TOKEN:-}"
KEY="${ANTHROPIC_API_KEY:-}"
if [ -z "$TOKEN$KEY" ]; then
  if on_sprite "test -s $APP/secrets/claude_token || test -s $APP/secrets/anthropic_api_key"; then
    say "Keeping the Claude credential already on the Sprite."
  else
    TOKEN="$(ask_secret 'Claude subscription token (run `claude setup-token` in another terminal), or Enter to give an API key instead: ')"
    [ -n "$TOKEN" ] || KEY="$(ask_secret 'Console API key: ')"
    [ -n "$TOKEN$KEY" ] || fail "Omnidelta needs a Claude subscription token or a Console API key"
  fi
fi
if [ -n "$TOKEN" ]; then
  printf '%s' "$TOKEN" | put_secret claude_token
  on_sprite "rm -f $APP/secrets/anthropic_api_key"
  say "Stored the Claude subscription token."
elif [ -n "$KEY" ]; then
  printf '%s' "$KEY" | put_secret anthropic_api_key
  on_sprite "rm -f $APP/secrets/claude_token"
  say "Stored the API key."
fi
unset TOKEN KEY

# 4. The Sprites token, for worker Sprites.
SPRITES="${SPRITES_TOKEN:-}"
if [ -z "$SPRITES" ] && ! on_sprite "test -s $APP/secrets/sprites_token"; then
  SPRITES="$(ask_secret 'Sprites token (org-slug/org-id/token-id/token-value), or Enter to skip; without it no fix is drafted: ')"
fi
if [ -n "$SPRITES" ]; then
  printf '%s' "$SPRITES" | put_secret sprites_token
  say "Stored the Sprites token."
fi
unset SPRITES

# 5. The Fly.io token, for deploys.
if [ -n "${FLY_API_TOKEN:-}" ]; then
  printf '%s' "$FLY_API_TOKEN" | put_secret fly_token
  say "Stored the Fly.io token."
fi

# 6. The service, on the Sprite's HTTP port. It starts at boot and after
# every wake.
say "Starting the service."
on_sprite "
set -e
if sprite-env services get omnidelta >/dev/null 2>&1; then
  sprite-env services delete omnidelta >/dev/null
fi
sprite-env services create omnidelta --cmd $APP/bin/omnidelta \
  --args serve,-addr,:8080,-data,$APP/data,-secrets,$APP/secrets \
  --env DISABLE_AUTOUPDATER=1,CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1 \
  --dir $APP --http-port 8080 --no-stream >/dev/null
for i in \$(seq 1 20); do
  if curl -fsS localhost:8080/healthz >/dev/null 2>&1; then exit 0; fi
  sleep 1
done
echo 'The service did not answer. Its log:' >&2
tail -n 20 /.sprite/logs/services/omnidelta.log >&2
exit 1
"
URL="$(sprite info -s "$SPRITE" 2>/dev/null | grep -oE 'https://[a-z0-9.-]+\.sprites\.app' | head -1 || true)"

# 7. Optionally, the hourly waker: a paused Sprite runs nothing until a
# request reaches its URL.
if [ "${OMNIDELTA_WAKER:-0}" = 1 ]; then
  command -v fly >/dev/null || fail "OMNIDELTA_WAKER=1 needs the fly CLI, signed in"
  [ -n "${SPRITES_TOKEN:-}" ] || fail "OMNIDELTA_WAKER=1 needs SPRITES_TOKEN: the waker calls the private URL with it"
  [ -n "$URL" ] || fail "could not read the Sprite's URL for the waker"
  WAKER="$SPRITE-waker-$(od -An -N3 -tx1 /dev/urandom | tr -d ' \n')"
  say "Creating the hourly waker $WAKER."
  fly apps create "$WAKER" >/dev/null
  printf 'SPRITES_TOKEN=%s\nSPRITE_URL=%s\n' "$SPRITES_TOKEN" "$URL" | fly secrets import --app "$WAKER" --stage >/dev/null
  fly machine run curlimages/curl:8.11.1 --app "$WAKER" --name waker --schedule hourly --restart no \
    --vm-size shared-cpu-1x --vm-memory 256 --entrypoint /bin/sh -- \
    -c 'curl -fsS -m 60 -X POST -H "Authorization: Bearer $SPRITES_TOKEN" "$SPRITE_URL/api/tick" -o /dev/null -w "tick %{http_code}\n"' >/dev/null
fi

# 8. Optionally, the public page's own Sprite. It serves a read-only page
# the agent writes to it and holds no credentials. Its name must not start
# with the agent's, which connectors are granted to; its URL stays private
# until you make it public in Settings, Public page.
if [ "${OMNIDELTA_LIVE:-0}" = 1 ]; then
  LIVE="${OMNIDELTA_LIVE_SPRITE:-omnidelta-live}"
  case "$LIVE" in
  "$SPRITE"*) fail "the public page's Sprite must not start with $SPRITE: the connectors would reach it" ;;
  esac
  if ! sprite list 2>/dev/null | grep -qx "$LIVE"; then
    say "Creating the Sprite $LIVE for the public page."
    sprite create --skip-console "$LIVE" >/dev/null
  fi
  on_live() { sprite exec --no-stdin -s "$LIVE" -- bash -c "$1"; }
  on_live "mkdir -p /home/sprite/bin /home/sprite/live"
  if [ -n "${OMNIDELTA_BINARY:-}" ]; then
    sprite file push -p "$OMNIDELTA_BINARY" "$LIVE:/home/sprite/bin/omnidelta.new" >/dev/null
  else
    fetch_binary "$LIVE" /home/sprite/bin/omnidelta.new
  fi
  on_live "
set -e
chmod 755 /home/sprite/bin/omnidelta.new
mv /home/sprite/bin/omnidelta.new /home/sprite/bin/omnidelta
if sprite-env services get omnidelta-live >/dev/null 2>&1; then
  sprite-env services delete omnidelta-live >/dev/null
fi
sprite-env services create omnidelta-live --cmd /home/sprite/bin/omnidelta \
  --args live,-addr,:8080,-dir,/home/sprite/live --dir /home/sprite --http-port 8080 --no-stream >/dev/null
"
  say "The public page's Sprite $LIVE is ready. Choose its apps in Settings, Public page."
fi

say ""
say "Omnidelta is running on $SPRITE${URL:+ at $URL}"
say ""
say "Next:"
say "  1. Add connectors in the Fly dashboard (your org, Sprites, Connectors), each with"
say "     the access policy name prefix $SPRITE: GitHub is required; TypeSafeAI, Tigris"
say "     and Exa are optional."
say "  2. Open the URL, go to Settings and check the connections."
say "  3. Under Apps, turn on Watch for the apps to look after."
