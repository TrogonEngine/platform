#!/bin/bash
# wayland-compositor-test.sh kwin|mutter: builds the platform tests and runs
# TestWaylandMultiWindowOnACompositor in a private nested compositor, with a
# throwaway HOME and XDG directories so the real desktop settings are never
# touched.
set -u
here=$(cd "$(dirname "$0")/.." && pwd) # internal/platform
W=${XDG_CACHE_HOME:-$HOME/.cache}/trogon-wayland-test; mkdir -p "$W"
(cd "$here" && go test -c -o "$W/platform.test" .) || exit 1
export XDG_RUNTIME_DIR=$(mktemp -d "$W/r.XXXX"); chmod 700 "$XDG_RUNTIME_DIR"
export HOME=$XDG_RUNTIME_DIR/home; mkdir -p "$HOME"
export XDG_CONFIG_HOME=$HOME/.config XDG_CACHE_HOME=$HOME/.cache XDG_DATA_HOME=$HOME/.local/share XDG_STATE_HOME=$HOME/.local/state
unset DISPLAY WAYLAND_DISPLAY DBUS_SESSION_BUS_ADDRESS
cat > "$XDG_RUNTIME_DIR/in.sh" <<IN
#!/bin/bash
unset DISPLAY
cd "$here"
TROGON_WAYLAND_COMPOSITOR_TEST=1 timeout -k 1 40 "$W/platform.test" -test.run 'TestWaylandMultiWindowOnACompositor' -test.v 2>&1 | grep -vE "level=(DEBUG|INFO)" | tail -40
echo "exit \${PIPESTATUS[0]}"
IN
chmod +x "$XDG_RUNTIME_DIR/in.sh"
case ${1:-} in
mutter) timeout -k 2 60 dbus-run-session -- mutter --headless --wayland --no-x11 --virtual-monitor 1280x720 -- "$XDG_RUNTIME_DIR/in.sh" ;;
kwin) timeout -k 2 60 dbus-run-session -- kwin_wayland --virtual --no-lockscreen --socket "tgwm-$$" --exit-with-session "$XDG_RUNTIME_DIR/in.sh" ;;
*) echo "usage: $0 kwin|mutter" >&2; rm -rf "$XDG_RUNTIME_DIR"; exit 2 ;;
esac 2>&1 | grep -E "^(=== |--- |ok|FAIL|exit|PASS|\s+wayland_|\s+\S+\.go:|panic|SIG|goroutine)" | head -60
rm -rf "$XDG_RUNTIME_DIR"
