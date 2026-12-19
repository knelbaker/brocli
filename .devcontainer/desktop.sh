#!/usr/bin/env bash
set -euo pipefail

umask 077
mkdir -p "$XDG_RUNTIME_DIR"
touch "$XAUTHORITY"
xauth add "$DISPLAY" . "$(openssl rand -hex 16)"
umask 022

children=()
cleanup() {
    if (( ${#children[@]} )); then
        kill "${children[@]}" 2>/dev/null || true
        wait || true
    fi
}
trap cleanup EXIT
trap 'exit 0' TERM INT

Xtigervnc "$DISPLAY" -geometry 1600x900 -depth 24 -auth "$XAUTHORITY" \
    -nolisten tcp -localhost yes -rfbport 5901 -SecurityTypes None -AlwaysShared &
children+=("$!")
for attempt in {1..100}; do
    if xdpyinfo >/dev/null 2>&1; then break; fi
    kill -0 "${children[0]}"
    sleep 0.1
done
xdpyinfo >/dev/null

dbus-run-session -- xfce4-session &
children+=("$!")
websockify --web /usr/share/novnc 0.0.0.0:6080 127.0.0.1:5901 &
children+=("$!")
wait -n
