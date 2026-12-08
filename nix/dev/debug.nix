# A headless Wayland session for checking the UI without a display: sway on
# the headless wlroots backend runs in the background, wayvnc serves it on
# localhost so a person can watch, and a command runs against it with the
# caller's standard streams, so it can be an MCP server on stdio. wayvnc needs
# wlroots' screencopy and virtual input protocols, which weston does not offer.
{
  writeShellApplication,
  makeFontsConf,
  coreutils,
  sway-unwrapped,
  wayvnc,
  dbus,
  adwaita-fonts,
  noto-fonts-cjk-sans,
  noto-fonts-color-emoji,
}:

let
  # Fixed fonts, so the session renders the same in a sandbox without
  # /etc/fonts and on a desktop.
  fontsConf = makeFontsConf {
    fontDirectories = [
      adwaita-fonts
      noto-fonts-cjk-sans
      noto-fonts-color-emoji
    ];
  };
in
writeShellApplication {
  name = "crychic-headless";
  runtimeInputs = [
    coreutils
    sway-unwrapped
    wayvnc
    dbus
  ];
  text = ''
    if [ "$#" -eq 0 ]; then
      echo "usage: crychic-headless COMMAND [ARG...]" >&2
      echo "env: CRYCHIC_HEADLESS_SIZE (default 1280x800), CRYCHIC_VNC_PORT (default 5900)" >&2
      exit 2
    fi
    size=''${CRYCHIC_HEADLESS_SIZE:-1280x800}
    vnc_port=''${CRYCHIC_VNC_PORT:-5900}

    if [ -z "''${XDG_RUNTIME_DIR:-}" ]; then
      XDG_RUNTIME_DIR=$(mktemp -d)
      export XDG_RUNTIME_DIR
    fi
    export FONTCONFIG_FILE=${fontsConf}
    unset DISPLAY WAYLAND_DISPLAY

    session=$(mktemp -d)
    sway_pid=
    # shellcheck disable=SC2329 # run by the EXIT trap
    stop_session() {
      if [ -n "$sway_pid" ]; then
        if [ -e "$session/env" ]; then
          swaymsg exit >/dev/null 2>&1 || kill "$sway_pid" 2>/dev/null || true
        else
          kill "$sway_pid" 2>/dev/null || true
        fi
        wait "$sway_pid" 2>/dev/null || true
      fi
      rm -rf "$session"
    }
    trap stop_session EXIT

    # sway's children see its session; this one hands it to the command.
    cat > "$session/ready" <<'EOF'
    printf 'export WAYLAND_DISPLAY=%q DBUS_SESSION_BUS_ADDRESS=%q SWAYSOCK=%q\n' \
      "$WAYLAND_DISPLAY" "$DBUS_SESSION_BUS_ADDRESS" "$SWAYSOCK" > "$1.tmp"
    mv "$1.tmp" "$1"
    EOF
    cat > "$session/config" <<EOF
    xwayland disable
    default_border none
    output HEADLESS-1 mode $size scale 1
    exec wayvnc 127.0.0.1 $vnc_port
    exec bash $session/ready $session/env
    EOF

    # Standard output belongs to the command, which may speak a protocol on it.
    WLR_BACKENDS=headless WLR_RENDERER=pixman WLR_LIBINPUT_NO_DEVICES=1 \
      dbus-run-session --config-file=${dbus}/share/dbus-1/session.conf -- \
      sway --config "$session/config" </dev/null >&2 &
    sway_pid=$!

    for _ in $(seq 100); do
      [ -e "$session/env" ] && break
      if ! kill -0 "$sway_pid" 2>/dev/null; then
        echo "crychic-headless: sway exited before the session was ready" >&2
        exit 1
      fi
      sleep 0.1
    done
    if [ ! -e "$session/env" ]; then
      echo "crychic-headless: the session was not ready after 10 seconds" >&2
      exit 1
    fi
    # shellcheck source=/dev/null
    . "$session/env"
    echo "crychic-headless: $size on $WAYLAND_DISPLAY, VNC on 127.0.0.1:$vnc_port" >&2

    status=0
    "$@" || status=$?
    exit "$status"
  '';
}
