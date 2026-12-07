# Sourced by capture-app.sh and capture-status.sh (not run on its own). Starts a headless Chromium on DEBUG_PORT for a
# screenshot that comes out the same on every run: Chromium, Node, Pillow and the fonts all come from one pinned nixpkgs
# revision, and Chromium sees only those fonts (a generated fonts.conf), never the fonts installed on this machine.
# Needs RUN (a scratch directory) and DEBUG_PORT; sets chromium, node, python and CH (the Chromium process). Source it
# before starting the loopback servers and natcheck (a natcheck host gives up after 30 s without a join), and with the
# user's own HOME, so nix finds its usual settings and cache.
NIXPKGS=github:NixOS/nixpkgs/1d060086d60cb76a40cf37109f979d88a5bd6396
nix build --no-link "$NIXPKGS#chromium" "$NIXPKGS#nodejs_24" "$NIXPKGS#ultimate-oldschool-pc-font-pack" "$NIXPKGS#dejavu_fonts"
chromium=$(nix build --no-link --print-out-paths "$NIXPKGS#chromium")/bin/chromium
node=$(nix build --no-link --print-out-paths "$NIXPKGS#nodejs_24")/bin/node
python=$(nix build --no-link --print-out-paths --impure --expr \
  "(builtins.getFlake \"$NIXPKGS\").legacyPackages.\${builtins.currentSystem}.python3.withPackages (p: [p.pillow])")/bin/python3
# The pixel font the app and the status page ask for (Px437 IBM VGA 8x16), and a fallback for the few symbols it lacks.
pcfonts=$(nix build --no-link --print-out-paths "$NIXPKGS#ultimate-oldschool-pc-font-pack")/share/fonts
dejavu=$(nix build --no-link --print-out-paths "$NIXPKGS#dejavu_fonts")/share/fonts
cat >"$RUN/fonts.conf" <<EOF
<?xml version="1.0"?>
<!DOCTYPE fontconfig SYSTEM "fonts.dtd">
<fontconfig>
  <dir>$pcfonts</dir>
  <dir>$dejavu</dir>
  <cachedir>$RUN/fontcache</cachedir>
  <config><rescan><int>0</int></rescan></config>
</fontconfig>
EOF
FONTCONFIG_FILE="$RUN/fonts.conf" TZ=UTC LANG=en_US.UTF-8 "$chromium" --headless=new --no-sandbox --disable-gpu \
  --hide-scrollbars --font-render-hinting=none --disable-font-subpixel-positioning --force-color-profile=srgb \
  --remote-debugging-port="$DEBUG_PORT" --user-data-dir="$RUN/chrome" about:blank >"$RUN/chrome.log" 2>&1 &
CH=$!
i=0; while ! curl -sf "http://127.0.0.1:$DEBUG_PORT/json/version" >/dev/null 2>&1 && [ $i -lt 300 ]; do sleep 0.2; i=$((i + 1)); done
curl -sf "http://127.0.0.1:$DEBUG_PORT/json/version" >/dev/null 2>&1 || { echo "capture: Chromium did not start" >&2; exit 1; }

# shrink SRC DEST COLOURS: the screenshot as an indexed PNG (smaller in the repository; the same input gives the same bytes).
shrink() {
  "$python" - "$1" "$2" "$3" <<'PY'
import sys
from PIL import Image
im = Image.open(sys.argv[1]).convert("RGB")
im.quantize(int(sys.argv[3]), method=Image.Quantize.MEDIANCUT, dither=Image.Dither.NONE).save(sys.argv[2], optimize=True)
PY
}
