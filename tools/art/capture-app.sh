#!/bin/sh
# Takes the in-app screenshots in docs/img/app-*.png: the real desktop app (re-psn-app ui) in headless Chromium, driven
# through its own screens (first run, Host, Play, saved servers with check history and a watched server's rooms, Profile,
# Home). Two loopback servers run beside it, each holding a room from lab/natcheck.c:
#   127.0.0.1:36100 (status page 127.0.0.1:36101): the Play target; alice hosts, and the C client's own test leaves a score.
#   127.0.0.2:36100 (status page 127.0.0.2:36101, -public-rooms): a saved server the app watches; bob hosts.
# Everything is synthetic and runs in a private HOME, so no settings or profile of yours are read or written.
#
# Repeatable output: browser-env.sh takes Chromium, Node, Pillow and the fonts from one pinned nixpkgs revision, and
# Chromium sees only those fonts, never the fonts installed on this machine. pin.mjs pins the window size, scale, time zone
# and language, freezes the page clock, and replaces the measured values the app shows (check times, ping and room ages,
# which differ on every run) and the random account ID with fixed example values. Two
# runs on the same machine give byte-identical PNGs; check with:  sh tools/art/capture-app.sh && sha256sum docs/img/app-*.png
# Another machine or CPU may still render a pixel differently, so these images are NOT part of make_art.py --check.
#
#   sh tools/art/capture-app.sh   # from the repository root on Linux (it uses 127.0.0.2); needs go, gcc, nix and curl,
#                                 # and ports 36100 and 36101 on 127.0.0.1 and 127.0.0.2, 37100, 3658, 3659 and 9399 free
set -eu
ROOT=$(cd "$(dirname "$0")/../.." && pwd)
RUN=$(mktemp -d)
APP='' CH='' SP='' AP='' WP='' BP=''
trap 'kill "$CH" "$APP" "$AP" "$BP" "$SP" "$WP" 2>/dev/null || true; sleep 1; rm -rf "$RUN" 2>/dev/null || true' EXIT
(cd "$ROOT" && go build -buildvcs=false -o "$RUN/re-psn" ./server)
(cd "$ROOT/app" && go build -buildvcs=false -o "$RUN/re-psn-app" ./cmd/re-psn-app)
ln -s "$ROOT/client" "$RUN/client"
(cd "$RUN" && gcc -std=gnu11 -o test_psnr client/psnr.c client/test_psnr.c && gcc -std=gnu11 -o natcheck client/psnr.c "$ROOT/lab/natcheck.c")
# The browser first: a natcheck host below gives up after 30 s without a join, so nothing slow may come after it.
DEBUG_PORT=9399
. "$ROOT/tools/art/browser-env.sh"
# The Play target: a room (alice hosting) and a score, then left running.
"$RUN/re-psn" -addr 127.0.0.1:36100 -http 127.0.0.1:36101 >"$RUN/play-server.log" 2>&1 &
SP=$!
# The watched server: its public rooms (bob hosting) are open to read at /api/rooms.
"$RUN/re-psn" -addr 127.0.0.2:36100 -http 127.0.0.2:36101 -public-rooms >"$RUN/watch-server.log" 2>&1 &
WP=$!
sleep 1
"$RUN/test_psnr" 127.0.0.1 36100 >/dev/null
"$RUN/natcheck" 127.0.0.1 alice host 3658 >/dev/null 2>&1 &
AP=$!
"$RUN/natcheck" 127.0.0.2 bob host 3659 >/dev/null 2>&1 &
BP=$!
sleep 1
mkdir -p "$RUN/home" "$RUN/profile" "$RUN/shots"
GAME=127.0.0.1:37100
HOME="$RUN/home" XDG_CONFIG_HOME="$RUN/home/.config" XDG_DATA_HOME="$RUN/home/.local/share" "$RUN/re-psn-app" ui --no-open --url-file "$RUN/link.txt" --profile-dir "$RUN/profile/p" >"$RUN/app.log" 2>&1 &
APP=$!
i=0; while [ ! -s "$RUN/link.txt" ] && [ $i -lt 50 ]; do sleep 0.2; i=$((i + 1)); done
[ -s "$RUN/link.txt" ] || { echo "capture-app: the app did not start" >&2; exit 1; }
"$node" "$ROOT/tools/art/capture-app.mjs" 9399 "$RUN/link.txt" "$RUN/shots" "$GAME" 127.0.0.1:36100 http://127.0.0.1:36101/ \
  127.0.0.2:36100 http://127.0.0.2:36101/
for f in "$RUN"/shots/app-*.png; do
  name=$(basename "$f")
  shrink "$f" "$ROOT/docs/img/$name" 64
  echo "capture-app: wrote docs/img/$name"
done
