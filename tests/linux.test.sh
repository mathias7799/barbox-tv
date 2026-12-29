#!/bin/sh
# Tests linux.sh with stand-ins for the browser, the screens and the desktop, in a home folder of its own.
# Nothing outside a temporary folder is read or written.
#
#   sh tests/linux.test.sh [shell]      the shell to test with: dash, bash, "busybox sh" (default: sh)
set -u
here=$(cd "$(dirname "$0")/.." && pwd)
shell=${1:-sh}
box=$(mktemp -d) || exit 1
failed=0
passed=0

# Only what these tests started, found by the temporary folder in its command line.
end_all() { for p in $(grep -laF "${box:?}" /proc/[0-9]*/cmdline 2>/dev/null | cut -d/ -f3); do [ "$p" = "$$" ] || kill -9 "$p" 2>/dev/null; done; }
trap 'end_all; rm -rf "${box:?}"' EXIT
trap 'exit 130' INT TERM

ok() { if eval "$2"; then passed=$((passed + 1)); else failed=$((failed + 1)); echo "FAILED: $1"; echo "        $2"; fi; }
until_true() { n=0; while [ $n -lt "$1" ]; do eval "$2" && return 0; sleep 1; n=$((n + 1)); done; return 1; }

# A new folder for each part, so nothing has to be removed in between.
part=0
fresh() {
  end_all
  part=$((part + 1))
  at_home=$box/$part/home run=$box/$part/run bin=$box/$part/bin log=$box/$part/log
  data=$at_home/.local/share/barbox-tv
  mkdir -p "$at_home" "$run" "$bin" "$log"
  # The tools the script may use, and no real browser or desktop tool.
  for tool in sh env cat sed awk grep tr sort head cut rm mkdir mv cp rmdir mktemp id date sleep ps kill readlink wc nohup setsid flock pkill timeout dirname dash bash busybox script; do
    real=$(command -v "$tool") && case "$real" in /*) ln -sf "$real" "$bin/$tool" ;; esac
  done
  # A browser that stays open until it is told to go, and says how it was opened. Exit code: the file "code", or 0.
  cat > "$bin/google-chrome" <<STUB
#!/bin/sh
for a in "\$@"; do printf '%s\n' "\$a"; done > "$log/args.\$\$"
echo "\$\$" >> "$log/opened"
trap 'exit \$(cat "$log/code" 2>/dev/null || echo 0)' TERM
[ -e "$log/broken" ] && exit 1
while :; do sleep 1; done
STUB
  cat > "$bin/xrandr" <<STUB
#!/bin/sh
cat "$log/screens" 2>/dev/null
STUB
  for name in systemd-inhibit gnome-session-inhibit; do
    cat > "$bin/$name" <<STUB
#!/bin/sh
echo "\$*" >> "$log/$name"
while :; do case "\$1" in --inhibit | --reason) shift 2 ;; --*) shift ;; *) break ;; esac; done
"\$@"
STUB
  done
  cat > "$bin/xset" <<STUB
#!/bin/sh
echo "\$*" >> "$log/xset"
[ "\$1" = q ] && printf '  timeout:  600    cycle:  600\n  DPMS is Enabled\n'
exit 0
STUB
  chmod +x "$bin/google-chrome" "$bin/xrandr" "$bin/systemd-inhibit" "$bin/gnome-session-inhibit" "$bin/xset"
}
one_screen() { printf 'Monitors: 1\n 0: +*HDMI-1 1920/530x1080/300+0+0  HDMI-1\n' > "$log/screens"; }
two_screens() { printf 'Monitors: 2\n 0: +*HDMI-1 1920/530x1080/300+0+0  HDMI-1\n 1: +HDMI-2 1280/530x720/300+1920+0  HDMI-2\n' > "$log/screens"; }

in_box() { env -i HOME="$at_home" PATH="$bin" XDG_RUNTIME_DIR="$run" DISPLAY=:none LANG="${lang:-en_GB.UTF-8}" XDG_CURRENT_DESKTOP="${desktop:-GNOME}" "$@"; }
# With no terminal, as from a script: every screen becomes a TV.
quiet() { in_box setsid -w $shell "$@" </dev/null; }
# At a terminal, with these answers typed.
typed() { answers=$1; shift; printf "$answers" | in_box script -qec "$*" /dev/null; }

opened() { cat "$log/opened" 2>/dev/null | wc -l; }
alive() { for p in $(cat "$log/opened" 2>/dev/null); do kill -0 "$p" 2>/dev/null && echo "$p"; done; }
alive_count() { alive | wc -l; }
player_pid() { cat "$run/barbox-tv/pid" 2>/dev/null; }
files() { find "$at_home" -type f | sed "s|$at_home/||" | LC_ALL=C sort; }

echo "== one TV"
fresh; one_screen
quiet "$here/linux.sh" > "$log/out" 2>&1
ok 'says it is done' 'grep -q "^Done" "$log/out"'
ok 'complains about nothing' '! grep -qiE "not found|error|unbound|syntax" "$log/out"'
ok 'opens the browser' 'until_true 8 "[ \$(alive_count) = 1 ]"'
args=$(cat "$log"/args.* | tr '\n' '|')
ok 'in full screen on BarBox, with its own profile' 'echo "$args" | grep -qF -- "--kiosk|https://tv.barbox.dk/|" && echo "$args" | grep -qF -- "--user-data-dir=$data/profiles/chrome-1|"'
ok 'does not place a lone TV' '! echo "$args" | grep -q -- --window-position'
ok 'writes only the files it says' '[ "$(files | grep -v profiles/ | tr "\n" " ")" = ".config/autostart/barbox-tv.desktop .local/share/applications/barbox-tv-remove.desktop .local/share/applications/barbox-tv.desktop .local/share/barbox-tv/log .local/share/barbox-tv/player.sh .local/share/barbox-tv/settings .local/share/barbox-tv/tvs " ]'
ok 'keeps the computer awake' 'grep -q "what=idle:sleep" "$log/systemd-inhibit" && grep -q "inhibit idle:suspend" "$log/gnome-session-inhibit"'
ok 'turns X11 blanking off' 'grep -q "s off -dpms" "$log/xset"'
ok 'a second start changes nothing' 'quiet "$data/player.sh" start | grep -q "already open" && [ $(alive_count) = 1 ]'

echo "== a crash, and a close by accident"
kill -9 $(alive)
ok 'comes back within seconds after a crash' 'until_true 7 "[ \$(opened) = 2 ] && [ \$(alive_count) = 1 ]"'
sleep 4
kill $(alive)
ok 'comes back within seconds after a close' 'until_true 7 "[ \$(opened) = 3 ] && [ \$(alive_count) = 1 ]"'
sleep 4
kill $(alive)
ok 'a second close within 20 s ends it' 'until_true 9 "[ -z \"\$(player_pid)\" ]"'
sleep 2
ok 'and nothing is opened again' '[ $(alive_count) = 0 ] && [ $(opened) = 3 ]'
ok 'puts X11 blanking back' 'tail -n 1 "$log/xset" | grep -q "s 600 600 +dpms"'

echo "== the player is ended by force"
quiet "$data/player.sh" start >/dev/null 2>&1 &
until_true 8 '[ $(alive_count) = 1 ] && [ -n "$(player_pid)" ]'
kill -9 "$(player_pid)"
ok 'the TV closes too' 'until_true 9 "[ \$(alive_count) = 0 ]"'
quiet "$data/player.sh" start >/dev/null 2>&1 &
ok 'and a new start works' 'until_true 8 "[ \$(alive_count) = 1 ]"'
ok 'stop closes it' 'quiet "$data/player.sh" stop; [ $(alive_count) = 0 ]'

echo "== a browser that cannot stay open"
touch "$log/broken"; before=$(opened)
quiet "$data/player.sh" start >/dev/null 2>&1 &
sleep 28
tries=$(($(opened) - before))
ok "is tried less often ($tries times in 28 s)" '[ $tries -ge 5 ] && [ $tries -le 8 ]'
quiet "$data/player.sh" stop; rm "$log/broken"

echo "== set up again, then undo"
echo remembered > "$data/profiles/chrome-1/cookie"
quiet "$here/linux.sh" > "$log/out" 2>&1
ok 'keeps the code the TV was given' '[ "$(cat "$data/profiles/chrome-1/cookie")" = remembered ]'
ok 'and there is one of everything' '[ "$(files | grep -c desktop$)" = 3 ] && [ "$(cat "$data/tvs")" = "1 -" ]'
until_true 8 '[ $(alive_count) = 1 ]'
in_box setsid -w $shell -s -- --remove < "$here/linux.sh" > "$log/out" 2>&1
ok 'the line people paste leaves no file' '[ -z "$(files)" ]'
ok 'and no browser' '[ $(alive_count) = 0 ]'
quiet "$here/linux.sh" --remove > "$log/out" 2>&1
ok 'undo twice is harmless' 'grep -q "not on this computer" "$log/out"'

echo "== two TVs"
fresh; two_screens
quiet "$here/linux.sh" > "$log/out" 2>&1
ok 'opens on both' 'until_true 9 "[ \$(alive_count) = 2 ]"'
ok 'each in the middle of its own screen' 'grep -qx -- "--window-position=760,390" "$log"/args.* && grep -qx -- "--window-position=2360,210" "$log"/args.*'
ok 'each with its own profile' 'grep -qx -- "--user-data-dir=$data/profiles/chrome-1" "$log"/args.* && grep -qx -- "--user-data-dir=$data/profiles/chrome-2" "$log"/args.*'
one_screen
ok 'a TV that goes off closes its own BarBox only' 'until_true 14 "[ \$(alive_count) = 1 ]"'
sleep 7
ok 'and does not open it on the other TV' '[ $(alive_count) = 1 ]'
two_screens
ok 'it comes back with the TV' 'until_true 14 "[ \$(alive_count) = 2 ]"'
kill $(alive | head -n 1); sleep 6
ok 'one closed comes back alone' '[ $(alive_count) = 2 ]'
kill $(alive | head -n 1)
ok 'the other closed just after: both stay closed' 'until_true 9 "[ \$(alive_count) = 0 ] && [ -z \"\$(player_pid)\" ]"'
quiet "$data/player.sh" stop

echo "== a TV whose window lands on the other screen"
fresh; two_screens
# The first window of TV 2 comes on TV 1; the next ones where they should.
cat > "$bin/xprop" <<STUB
#!/bin/sh
if [ "\$1" = -root ]; then echo "_NET_CLIENT_LIST(WINDOW): window id # \$(sed 's/^/0x/' "$log/opened" | tr '\n' ',' | sed 's/,\$//; s/,/, /g')"; exit; fi
echo "_NET_WM_PID(CARDINAL) = \${2#0x}"
STUB
cat > "$bin/xwininfo" <<STUB
#!/bin/sh
at=0; wide=1920
if grep -q 'chrome-2' "$log/args.\${2#0x}" && { [ -e "$log/never" ] || [ "\$(cat "$log"/args.* | grep -c chrome-2)" -gt 1 ]; }; then at=1920; wide=1280; fi
[ -e "$log/never" ] && at=0
printf '  Absolute upper-left X:  %s\n  Absolute upper-left Y:  0\n  Width: %s\n  Height: 720\n' \$at \$wide
STUB
chmod +x "$bin/xprop" "$bin/xwininfo"
quiet "$here/linux.sh" >/dev/null 2>&1
ok 'is opened again' 'until_true 20 "[ \$(opened) = 3 ]"'
sleep 14
ok 'and then left alone' '[ $(opened) = 3 ] && [ $(alive_count) = 2 ] && [ $(grep -c "another screen, trying again" "$data/log") = 1 ]'
touch "$log/never"; quiet "$data/player.sh" stop; before=$(opened)
quiet "$data/player.sh" start >/dev/null 2>&1 &
sleep 60
ok 'a desktop that never obeys is tried three times' '[ $(($(opened) - before)) = 5 ] && [ $(alive_count) = 2 ] && grep -q "this desktop puts" "$data/log"'
quiet "$data/player.sh" stop

echo "== choosing at a terminal, in Danish"
fresh; two_screens
quiet "$here/linux.sh" > "$log/out" 2>&1; quiet "$data/player.sh" stop
lang=da_DK.UTF-8 typed '\n2\n\n' "$shell $here/linux.sh" > "$log/out" 2>&1
lang=
ok 'asks in Danish' 'grep -q "Hvilke numre er fjernsyn" "$log/out" && grep -q "Det er gjort" "$log/out"'
ok 'showed a number on each screen' 'grep -q "sans-serif.>1$" "$log"/args.* && grep -q "sans-serif.>2$" "$log"/args.*'
ok 'only the chosen one, which keeps its number' '[ "$(cat "$data/tvs")" = "2 HDMI-2" ]'
ok 'the numbers left nothing' '[ -z "$(ls "$data/profiles" | grep number)" ]'
quiet "$data/player.sh" stop
typed '\nx\n9\n1 2\n\n' "$shell $here/linux.sh" > "$log/out" 2>&1
ok 'asks again after a wrong answer' '[ $(grep -c "Type only numbers" "$log/out") = 2 ] && [ "$(tr "\n" , < "$data/tvs")" = "1 HDMI-1,2 HDMI-2," ]'
typed 'n\n' "$shell $data/player.sh remove --ask" > "$log/out" 2>&1
ok 'the menu entry asks, and no means no' '[ -e "$data/player.sh" ]'
typed 'y\n' "$shell $data/player.sh remove --ask" > "$log/out" 2>&1
ok 'and yes means yes' '[ -z "$(files)" ]'

echo "== the Raspberry Pi desktop"
fresh; one_screen; desktop=labwc:wlroots
own=$at_home/.config/labwc/autostart
mkdir -p "$at_home/.config/labwc"; echo 'my-own-program &' > "$own"
quiet "$here/linux.sh" >/dev/null 2>&1; quiet "$here/linux.sh" >/dev/null 2>&1
ok 'one line in its start file, however often' '[ $(grep -c "player.sh" "$own") = 1 ]'
quiet "$here/linux.sh" --remove >/dev/null 2>&1
ok 'undo gives the file back' '[ "$(cat "$own")" = "my-own-program &" ]'
fresh; one_screen
own=$at_home/.config/labwc/autostart
quiet "$here/linux.sh" >/dev/null 2>&1
ok 'makes the file where there is none' '[ $(grep -c "player.sh" "$own") = 1 ]'
quiet "$here/linux.sh" --remove >/dev/null 2>&1
ok 'and removes one it made' '[ ! -e "$own" ]'
desktop=

echo "== Edge"
fresh; one_screen; mv "$bin/google-chrome" "$bin/microsoft-edge"
quiet "$here/linux.sh" > "$log/out" 2>&1
until_true 8 '[ $(alive_count) = 1 ]'
args=$(cat "$log"/args.* | tr '\n' '|')
ok 'never gets --kiosk, which forgets the code' 'echo "$args" | grep -qF -- "--start-fullscreen|--app=https://tv.barbox.dk/|" && ! echo "$args" | grep -q -- "--kiosk"'

echo "== nothing to use"
fresh; one_screen; rm "$bin/google-chrome"
quiet "$here/linux.sh" > "$log/out" 2>&1; code=$?
ok 'says how to get a browser and changes nothing' '[ $code = 1 ] && grep -q "google.com/chrome" "$log/out" && [ -z "$(files)" ]'
quiet "$here/linux.sh" wat > "$log/out" 2>&1; code=$?
ok 'refuses a word it does not know' '[ $code = 2 ] && [ -z "$(files)" ]'

echo "== a download that breaks off"
fresh; one_screen
size=$(wc -c < "$here/linux.sh")
cuts=0; at=1
while [ "$at" -lt $((size - 1)) ]; do
  head -c "$at" "$here/linux.sh" | in_box setsid -w $shell >/dev/null 2>&1
  if [ -n "$(files)" ] || [ -e "$log/opened" ]; then echo "  something happened when cut at $at of $size"; cuts=$((cuts + 1)); break; fi
  if [ "$at" -gt $((size - 40)) ]; then at=$((at + 1)); else at=$((at + 211)); fi
done
ok 'does nothing, wherever it is cut' '[ $cuts = 0 ]'

echo
echo "$shell: $passed passed, $failed failed"
[ "$failed" = 0 ]
