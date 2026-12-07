#!/bin/sh
# Takes docs/status.png: a screenshot of the status page of a real server on loopback, in headless Chromium.
# The state on the page is real too: the C client's own test (client/test_psnr.c) leaves a leaderboard, and
# natcheck (lab/natcheck.c) as alice hosts a room and waits, as in the README Example. The page is the server's own HTML.
#
# Repeatable output: browser-env.sh takes Chromium, Node, Pillow and the fonts from one pinned nixpkgs revision, and
# pin.mjs freezes the page clock and replaces the measured values (round trips, room ages, uptime) with fixed example
# values. Two runs on the same machine give byte-identical PNGs; check with:  sh tools/art/capture-status.sh && sha256sum docs/status.png
# Another machine or CPU may still render a pixel differently, so this image is NOT part of make_art.py --check.
#
#   sh tools/art/capture-status.sh   # from the repository root; needs go, gcc, nix and curl, and ports 36100-36101, 3658 and 9398 free
set -eu
ROOT=$(cd "$(dirname "$0")/../.." && pwd)
RUN=$(mktemp -d)
SP= AP= CH=
trap 'kill "$CH" "$AP" "$SP" 2>/dev/null || true; sleep 1; rm -rf "$RUN" 2>/dev/null || true' EXIT
(cd "$ROOT" && go build -buildvcs=false -o "$RUN/re-psn" ./server)
ln -s "$ROOT/client" "$RUN/client"
ln -s "$ROOT/lab" "$RUN/lab"
# The browser first: the natcheck host below gives up after 30 s without a join, so nothing slow may come after it.
DEBUG_PORT=9398
. "$ROOT/tools/art/browser-env.sh"
cd "$RUN"
gcc -std=gnu11 -o natcheck client/psnr.c lab/natcheck.c
gcc -std=gnu11 -o test_psnr client/psnr.c client/test_psnr.c
./re-psn -http 127.0.0.1:36101 >/dev/null 2>&1 &
SP=$!
sleep 1
./test_psnr 127.0.0.1 36100 >/dev/null
./natcheck 127.0.0.1 alice host 3658 >/dev/null 2>&1 &
AP=$!
sleep 1
curl -s http://127.0.0.1:36101/api/stats >/dev/null
"$node" "$ROOT/tools/art/capture-status.mjs" "$DEBUG_PORT" http://127.0.0.1:36101/ "$RUN/raw.png"
shrink "$RUN/raw.png" "$ROOT/docs/status.png" 32
echo "capture-status: wrote docs/status.png"
