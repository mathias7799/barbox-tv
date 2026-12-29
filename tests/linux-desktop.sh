#!/bin/sh
# linux.sh on a real desktop with two screens, a real browser and the line people paste. The desktops run without a
# monitor, in a home folder of their own.
#
#   sh tests/linux-desktop.sh labwc     Raspberry Pi OS' desktop: labwc wtype wlr-randr grim swayidle xwayland
#   sh tests/linux-desktop.sh gnome     Debian's and Ubuntu's: gnome-shell xwayland
#   sh tests/linux-desktop.sh x11       an older desktop: xserver-xorg-core xserver-xorg-video-dummy openbox xdotool
#
# Also needed: Node, curl, dbus, x11-xserver-utils, x11-utils, imagemagick, and Google Chrome or, without it, Edge.
# Made for a test runner.
# Pictures are left in the folder "pictures".
set -u
here=$(cd "$(dirname "$0")/.." && pwd)
kind=${1:-}
case "$kind" in labwc | gnome | x11) ;; *) sed -n '2,13s/^# \{0,1\}//p' "$0"; exit 2 ;; esac
box=$(mktemp -d) || exit 1
home=$box/home run=$box/run log=$box/said.log
data=$home/.local/share/barbox-tv
port=18520
pictures=$PWD/pictures
mkdir -p "$home/.config" "$run" "$pictures"
chmod 700 "$run"
failed=0 passed=0 desktop='' server=''

ok() { if eval "$2"; then passed=$((passed + 1)); echo "  ok     $1"; else failed=$((failed + 1)); echo "  FAILED $1"; echo "         $2"; tail -n 5 "$data/log" 2>/dev/null | sed 's/^/         player: /'; fi; }
until_true() { n=0; while [ $n -lt "$1" ]; do eval "$2" && return 0; sleep 1; n=$((n + 1)); done; return 1; }
# Everything started here has the temporary folder in its command line or its environment.
end_all() { for p in $(grep -laF "${box:?}" /proc/[0-9]*/environ /proc/[0-9]*/cmdline 2>/dev/null | cut -d/ -f3 | sort -u); do [ "$p" = "$$" ] || kill -9 "$p" 2>/dev/null; done; }
finish() {
  picture 9-end
  if [ "$failed" != 0 ]; then
    echo '--- player'; cat "$data/log" 2>/dev/null
    echo '--- page'; tail -n 8 "$log" 2>/dev/null
    echo '--- desktop'; tail -n 40 "$box/desktop.log" 2>/dev/null
  fi
  end_all
  rm -rf "${box:?}"
}
trap finish EXIT
trap 'exit 130' INT TERM

# A program in the running desktop, as if it was opened there.
within() { env -i $(cat "$box/env") timeout 25 "$@"; }

clean_env() { env -i HOME="$home" XDG_RUNTIME_DIR="$run" PATH="$PATH" LANG=C.UTF-8 BARBOX_TV_ADDRESS="http://127.0.0.1:$port/" "$@"; }

# Starts the desktop, and waits until its environment is known.
sign_in() {
  rm -f "$box/env"
  # What a program in the desktop sees, so others can be started beside it.
  printf '#!/bin/sh\nenv | grep -E "^(HOME|XDG_[A-Z_]*|PATH|LANG|DISPLAY|WAYLAND_DISPLAY|XAUTHORITY|DBUS_SESSION_BUS_ADDRESS|BARBOX_TV_ADDRESS)=" | grep -v " " > "%s/env.new"; mv "%s/env.new" "%s/env"\n' "$box" "$box" "$box" > "$box/tell"
  chmod +x "$box/tell"
  case "$kind" in
    labwc)
      clean_env XDG_CURRENT_DESKTOP=labwc:wlroots XDG_SESSION_TYPE=wayland WLR_BACKENDS=headless WLR_HEADLESS_OUTPUTS=2 \
        WLR_RENDERER=pixman WLR_LIBINPUT_NO_DEVICES=1 dbus-run-session -- labwc -m -s "$box/tell" > "$box/desktop.log" 2>&1 &
      until_true 20 '[ -s "$box/env" ]' || { echo 'the desktop did not start'; cat "$box/desktop.log"; exit 1; }
      within wlr-randr --output HEADLESS-1 --pos 0,0 --output HEADLESS-2 --custom-mode 1920x1080 --pos 1280,0 || :
      ;;
    gnome)
      clean_env XDG_CURRENT_DESKTOP=ubuntu:GNOME XDG_SESSION_TYPE=wayland dbus-run-session -- sh -c '
        gnome-shell --headless --wayland --unsafe-mode --virtual-monitor 1920x1080 --virtual-monitor 1280x720 --wayland-display barbox-0 &
        sleep 8
        export WAYLAND_DISPLAY=barbox-0
        for x in /tmp/.X11-unix/X*; do DISPLAY=:${x##*X}; break; done
        for a in "$XDG_RUNTIME_DIR"/.mutter-Xwaylandauth.*; do XAUTHORITY=$a; done
        export DISPLAY XAUTHORITY
        "$1"; wait' sh "$box/tell" > "$box/desktop.log" 2>&1 &
      until_true 30 '[ -s "$box/env" ]' || { echo 'the desktop did not start'; cat "$box/desktop.log"; exit 1; }
      ;;
    x11)
      # Xorg with its "dummy" card, which has several outputs and no monitor.
      cat > "$box/xorg.conf" <<CONF
Section "Device"
  Identifier "card"
  Driver "dummy"
  VideoRam 256000
EndSection
Section "Monitor"
  Identifier "monitor"
  HorizSync 5.0-1000.0
  VertRefresh 5.0-200.0
  Modeline "tv1" 148.50 1920 2008 2052 2200 1080 1084 1089 1125
  Modeline "tv2" 74.25 1280 1390 1430 1650 720 725 730 750
EndSection
Section "Screen"
  Identifier "screen"
  Device "card"
  Monitor "monitor"
  DefaultDepth 24
  SubSection "Display"
    Depth 24
    Modes "tv1" "tv2"
    Virtual 3200 1080
  EndSubSection
EndSection
CONF
      sudo pkill -x Xorg; sleep 1
      sudo Xorg :77 -ac -noreset -novtswitch -sharevts -config "$box/xorg.conf" -logfile "$box/xorg.log" > "$box/desktop.log" 2>&1 &
      sleep 4
      clean_env DISPLAY=:77 XDG_CURRENT_DESKTOP=LXDE XDG_SESSION_TYPE=x11 dbus-run-session -- sh -c '
        xrandr --output DUMMY0 --mode tv1 --pos 0x0
        xrandr --addmode DUMMY1 tv2; xrandr --output DUMMY1 --mode tv2 --pos 1920x0
        xrandr
        xset s 600 600
        openbox & sleep 2; "$1"; wait' sh "$box/tell" >> "$box/desktop.log" 2>&1 &
      until_true 20 '[ -s "$box/env" ]' || { echo 'the desktop did not start'; cat "$box/desktop.log"; exit 1; }
      ;;
  esac
  sleep 2
}
sign_out() { end_all; sleep 2; }
serve() { node "$here/tests/page-server.mjs" "$port" "$log" "$box" & server=$!; sleep 1; }

picture() {
  file=$pictures/$kind-$1.png
  case "$kind" in
    labwc) within grim "$file" ;;
    x11) within import -window root "$file" ;;
    gnome) within gdbus call --session --dest org.gnome.Shell.Screenshot --object-path /org/gnome/Shell/Screenshot --method org.gnome.Shell.Screenshot.Screenshot false false "$file" ;;
  esac >/dev/null 2>&1 || echo "  no picture $1"
}
# The page is one plain colour, so anything else has something over it: a panel, a bubble, another window.
uncovered() {
  # GNOME says in a notification that the screen cannot lock without its sign-in program, which is not here.
  [ "$kind" != gnome ] || shell_eval 'Main.messageTray.getSources().forEach(s => s.destroy())' >/dev/null
  picture check
  file=$pictures/$kind-check.png
  [ -s "$file" ] || return 1
  left=$(screens_now | tr ' ' '\n' | cut -d, -f1 | sort -n | grep -m 1 .)
  for screen in $(screens_now); do
    IFS=, read -r x y w h <<SCREEN
$screen
SCREEN
    # The part of the screen that is another colour. A mouse pointer, which some desktops paint into the picture, is less.
    other=$(convert "$file" -crop "${w}x$h+$((x - left))+$y" +repage -alpha off -fill white +opaque '#112233' -fill black -opaque '#112233' -colorspace gray -format '%[fx:mean<0.001?0:mean]' info: 2>/dev/null)
    [ "$other" = 0 ] || { echo "         screen $screen: ${other:-no picture} of it is something else"; return 1; }
  done
}
shell_eval() { within gdbus call --session --dest org.gnome.Shell --object-path /org/gnome/Shell --method org.gnome.Shell.Eval "$1"; }
alt_f4() {
  case "$kind" in
    labwc) within wtype -M alt -k F4 -m alt ;;
    x11) within xdotool key --clearmodifiers alt+F4 ;;
    gnome) shell_eval 'const C = imports.gi.Clutter; const k = C.get_default_backend().get_default_seat().create_virtual_device(C.InputDeviceType.KEYBOARD_DEVICE); let t = Date.now() * 1000; k.notify_keyval(t, C.KEY_Alt_L, C.KeyState.PRESSED); k.notify_keyval(t + 1, C.KEY_F4, C.KeyState.PRESSED); k.notify_keyval(t + 2, C.KEY_F4, C.KeyState.RELEASED); k.notify_keyval(t + 3, C.KEY_Alt_L, C.KeyState.RELEASED); 1' ;;
  esac
}

lines() { grep -c "$1" "$log" 2>/dev/null || :; }
codes() { sed -n 's/.*"opened":"\([a-z0-9]*\)".*/\1/p' "$log" | sort -u | tr '\n' ' '; }
# Where each TV last said it was, in order.
places() { for c in $(codes); do grep "\"tv\":\"$c\"" "$log" | tail -n 1 | sed -n 's/.*"place":\[\([^]]*\)\].*/\1/p'; done | sort | tr '\n' ' '; }
screens_now() { within xrandr --current --listactivemonitors | sed -n 's|.* \([0-9]*\)/[0-9]*x\([0-9]*\)/[0-9]*+\([0-9]*\)+\([0-9]*\) .*|\3,\4,\1,\2|p' | sort | tr '\n' ' '; }
browsers() { for n in 1 2; do within env BARBOX_TV_LIBRARY=1 sh -c '. "$1"; browser=$(find_browser); browsers_of "$(profile "$2")"' sh "$box/player" "$n"; done | wc -l; }

echo "$kind"
# The player outside its folder, so it can still be asked after it has been removed.
sed -n "/<<'BARBOX_TV_PLAYER'/,/^BARBOX_TV_PLAYER/p" "$here/linux.sh" | sed '1d;$d' > "$box/player"
if [ "$kind" = labwc ]; then
  # What raspi-config writes when screen blanking is on, only quicker.
  mkdir -p "$home/.config/labwc"
  echo "swayidle -w timeout 25 'touch $box/blanked' &" > "$home/.config/labwc/autostart"
fi
: > "$log"
serve
sign_in
echo "  screens: $(screens_now)"
[ "$(screens_now | wc -w)" = 2 ] || { cat "$box/env"; within xrandr; tail -n 60 "$box/desktop.log"; }
ok 'has two screens' '[ "$(screens_now | wc -w)" = 2 ]'
find "$home" | sort > "$box/before"

within sh -c "curl -fsSL http://127.0.0.1:$port/linux | setsid -w sh" > "$box/out" 2>&1
sed 's/^/    | /' "$box/out"
ok 'curl | sh sets up' 'grep -q "^Done" "$box/out" && [ "$(grep -c . "$data/tvs")" = 2 ]'
ok 'BarBox opens on both TVs' 'until_true 60 "[ \$(codes | wc -w) = 2 ]"'
ok 'each on its own screen, all of it' 'until_true 30 "[ \"\$(places)\" = \"\$(screens_now)\" ]"'
echo "  windows: $(places)"
[ "$kind" != gnome ] || shell_eval 'JSON.stringify([Main.overview.visible, global.get_window_actors().map(w => { const r = w.meta_window.get_frame_rect(); return [w.meta_window.get_wm_class(), r.x, r.y, r.width, r.height, w.meta_window.is_fullscreen()] })])'
echo "  what the player sees of the windows, and how long it takes:"
for n in 1 2; do
  within env BARBOX_TV_LIBRARY=1 sh -c '. "$1"; browser=$(setting browser); for p in $(browsers_of "$(profile "$2")"); do from=$(date +%s); seen=$(window_of "$p"); echo "    TV $2, process $p: ${seen:-nothing}, $(($(date +%s) - from)) s"; done' sh "$data/player.sh" "$n"
done
within xprop -root _NET_CLIENT_LIST
picture 1-open
ok 'nothing lies over it' 'until_true 20 uncovered'
ok 'with sound, without a click' '[ $(lines "\"sound\":\"running\"") -ge 2 ]'
ok 'nothing was opened on the wrong screen on the way' '! grep -q "another screen" "$data/log"'
if within systemd-inhibit --what=idle:sleep --mode=block true 2>/dev/null; then
  ok 'sleep is held off' 'within systemd-inhibit --list 2>/dev/null | grep "BarBox TV" | grep -q block'
else echo '  (no logind session here, so holding off sleep is not tested)'; fi
[ "$kind" != x11 ] || ok 'X11 does not blank the screen' 'within xset q | grep -q "timeout:  0"'

sleep 32
if [ "$kind" = labwc ]; then
  ok 'the screen was not blanked' '[ ! -e "$box/blanked" ]'
  within wlr-randr --output HEADLESS-2 --off
  sleep 3; echo '  with one TV off:'; within xrandr --current; within xrandr --current --listactivemonitors; within xrandr --listactivemonitors; within wlr-randr | grep -E '^HEAD|Enabled'
  ok 'a TV that is turned off closes its BarBox' 'until_true 25 "[ \$(browsers) = 1 ]"'
  sleep 8; ok 'and it does not cover the other TV' '[ "$(browsers)" = 1 ]'
  within wlr-randr --output HEADLESS-2 --on --custom-mode 1920x1080 --pos 1280,0
  before=$(lines '"opened"')
  ok 'turned on again, it is back' 'until_true 30 "[ \$(browsers) = 2 ] && [ \$(lines '\''\"opened\"'\'') -gt $before ]"'
  ok 'on its own screen' 'until_true 20 "[ \"\$(places)\" = \"\$(screens_now)\" ]"'
  echo "  windows: $(places)"
  sleep 5
fi

before=$(lines '"opened"')
alt_f4
ok 'Alt+F4 once: it comes back' 'until_true 20 "[ \$(lines '\''\"opened\"'\'') -gt $before ]"'
ok 'and nothing lies over it' 'until_true 20 uncovered'
sleep 3
alt_f4
ok 'Alt+F4 twice: all of it stays closed' 'until_true 25 "[ \$(browsers) = 0 ]" && sleep 6 && [ "$(browsers)" = 0 ]'
picture 2-closed
ok 'and sleep is allowed again' '! within systemd-inhibit --list 2>/dev/null | grep -q "BarBox TV"'
[ "$kind" != x11 ] || ok 'X11 blanks again as before' 'within xset q | grep -q "timeout:  600"'
ok 'both TVs still have the code they were given' '[ "$(codes | wc -w)" = 2 ]'

echo '  signed out and in again'
sign_out
before=$(lines '"opened"')
sign_in
# labwc reads its own start file. The others start these entries from their session program, which is not here.
[ "$kind" = labwc ] || within gio launch "$home/.config/autostart/barbox-tv.desktop"
# The network is late, as it often is on Wi-Fi.
sleep 12
serve
ok 'BarBox opens by itself on both, also when the network comes later' 'until_true 60 "[ \$((\$(lines '\''\"opened\"'\'') - $before)) -ge 2 ]"'
ok 'with the codes from last time' '[ "$(codes | wc -w)" = 2 ]'
ok 'each on its own screen' 'until_true 30 "[ \"\$(places)\" = \"\$(screens_now)\" ]"'
ok 'nothing lies over it' 'until_true 20 uncovered'
picture 3-signed-in-again

within sh -c "curl -fsSL http://127.0.0.1:$port/linux | setsid -w sh -s -- --remove" > "$box/out" 2>&1
sed 's/^/    | /' "$box/out"
ok 'the --remove line closes it' '[ "$(browsers)" = 0 ]'
find "$home" -iname '*barbox*' > "$box/left"
grep -rl barbox "$home/.config/labwc" >> "$box/left" 2>/dev/null
ok 'and leaves nothing of BarBox' '[ ! -s "$box/left" ]'
cat "$box/left"
[ "$kind" != labwc ] || ok 'and what was in the start file' 'grep -q "^swayidle" "$home/.config/labwc/autostart"'

echo "$kind: $passed passed, $failed failed"
[ "$failed" = 0 ]
