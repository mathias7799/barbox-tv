#!/bin/sh
# BarBox TV for Linux: turns this computer into a player for the bar's TVs.
#
#   curl -fsSL https://tv.barbox.dk/linux | sh                  set up, or set up again
#   curl -fsSL https://tv.barbox.dk/linux | sh -s -- --remove   remove everything again
#
# It only writes in your own home folder, installs nothing and never asks for an administrator's password.
# What it writes is listed in README.md. MIT licence, https://tv.barbox.dk/
#
# Everything below is a function until the very last line, so a download that breaks off half way does nothing.

set -u

setup() {
  umask 077
  work=$(mktemp -d) || return 1
  trap 'rm -rf "${work:?}"' EXIT
  trap 'exit 130' INT TERM HUP
  write_player "$work/player.sh"
  # The player is also the library this script is built on: one place knows about screens, browsers and folders.
  BARBOX_TV_LIBRARY=1
  . "$work/player.sh"

  case "${1:-}" in
    '') ;;
    --remove) remove; return ;;
    *) say "Kender ikke \"$1\". Skriv ingenting for at sætte op, eller --remove for at fjerne." \
           "Unknown word \"$1\". Say nothing to set up, or --remove to remove."; return 2 ;;
  esac

  if [ "$(id -u)" = 0 ]; then
    say 'Kør linjen uden sudo, som den bruger computeren logger ind med. Der er ikke ændret noget.' \
        'Run the line without sudo, as the user this computer signs in with. Nothing was changed.'
    return 1
  fi

  title 'BarBox på jeres fjernsyn' 'BarBox on your TVs'

  if ! browser=$(find_browser); then
    say 'Der er ingen browser, som BarBox kan bruge. Der er ikke ændret noget.' \
        'There is no browser here that BarBox can use. Nothing was changed.'
    say 'Hent Google Chrome på https://www.google.com/chrome/ og kør linjen igen.' \
        'Get Google Chrome from https://www.google.com/chrome/ and run the line again.'
    say 'På en Raspberry Pi: sudo apt install chromium' 'On a Raspberry Pi: sudo apt install chromium'
    return 1
  fi

  old_tvs=$(cat "$data/tvs" 2>/dev/null)
  choose_tvs || return 1

  # A player that is already running must not write in the folder while it is changed.
  if [ -e "$data/player.sh" ]; then (browser=$(setting browser); stop_player); fi

  mkdir -p "$data" "$config/autostart" "$apps" || return 1
  cp "$work/player.sh" "$data/player.sh.new" && mv "$data/player.sh.new" "$data/player.sh" || return 1
  printf 'browser=%s\naddress=%s\n' "$browser" "$address" > "$data/settings"
  printf '%s\n' "$tvs" > "$data/tvs"
  write_entries
  labwc_line

  summary
  if [ -z "${DISPLAY:-}${WAYLAND_DISPLAY:-}" ]; then
    say 'Genstart computeren, så åbner BarBox.' 'Restart the computer, and BarBox opens.'
    return 0
  fi
  if has_terminal; then
    say 'Tryk Enter for at åbne BarBox nu.' 'Press Enter to open BarBox now.'
    read -r _ </dev/tty || :
  fi
  if command -v setsid >/dev/null; then
    setsid sh "$data/player.sh" start >/dev/null 2>&1 </dev/null &
  else
    nohup sh "$data/player.sh" start >/dev/null 2>&1 </dev/null &
  fi
}

# Sets $tvs: one line for each TV, "<number> <screen>". A lone screen is written "-": wherever the desktop puts it.
choose_tvs() {
  tvs='1 -'
  found=$(screens)
  count=$(count_lines "$found")
  if [ "$count" -lt 2 ]; then
    plugged=$(cat /sys/class/drm/*/status 2>/dev/null | grep -cx connected)
    if [ "$count" -eq 0 ] && [ "${plugged:-0}" -gt 1 ]; then
      if [ -z "${DISPLAY:-}${WAYLAND_DISPLAY:-}" ]; then
        say 'Der er flere skærme på. Kør linjen på selve computeren, ikke udefra, så I kan vælge mellem dem.' \
            'There is more than one screen. Run the line on the computer itself, not from outside, to choose between them.'
      else
        say 'Der er flere skærme på, men programmet xrandr mangler, så BarBox kommer kun på én af dem.' \
            'There is more than one screen, but the program xrandr is missing, so BarBox goes on one of them only.'
        say 'Til flere: sudo apt install x11-xserver-utils, og kør linjen igen.' \
            'For more: sudo apt install x11-xserver-utils, and run the line again.'
      fi
    fi
    return 0
  fi

  say "Der er $count skærme på computeren:" "There are $count screens on this computer:"
  printf '%s\n' "$found" | {
    number=0
    while read -r name _ _ wide high; do
      number=$((number + 1))
      printf '  %s: %s, %sx%s\n' "$number" "$name" "$wide" "$high"
    done
  }
  if ! has_terminal; then
    picked=$(seq_to "$count")
  else
    say 'Om lidt viser hver skærm sit nummer i 8 sekunder. Læg mærke til, hvad der står på hvert fjernsyn.' \
        'In a moment every screen shows its number for 8 seconds. Note what each TV says.'
    say 'Tryk Enter, når I er klar.' 'Press Enter when you are ready.'
    read -r _ </dev/tty || return 1
    show_numbers "$found"
    say 'Kom to numre på samme skærm, kan dette skrivebord ikke styre, hvor vinduer åbner. Vælg så kun ét fjernsyn.' \
        'If two numbers came on one screen, this desktop cannot steer where windows open. Then choose one TV only.'
    while :; do
      say 'Hvilke numre er fjernsyn, der skal vise BarBox? Skriv dem med mellemrum, eller tryk Enter for alle.' \
          'Which numbers are TVs that should show BarBox? Type them with spaces, or press Enter for all.'
      read -r picked </dev/tty || return 1
      picked=$(printf '%s' "$picked" | tr ',;' '  ' | tr -s ' ')
      case "$picked" in '' | ' ') picked=$(seq_to "$count") ;; esac
      good=yes
      for number in $picked; do
        case "$number" in *[!0-9]* | 0*) good=no ;; *) [ "${#number}" -lt 4 ] && [ "$number" -le "$count" ] || good=no ;; esac
      done
      [ "$good" = yes ] && break
      say "Skriv kun tal fra 1 til $count." "Type only numbers from 1 to $count."
    done
  fi
  names=$(for number in $picked; do printf '%s\n' "$found" | sed -n "${number}s/ .*//p"; done)
  tvs=$(number_tvs "$old_tvs" "$names")
}

seq_to() { n=1; while [ "$n" -le "$1" ]; do printf '%s ' "$n"; n=$((n + 1)); done; }

# Gives each screen a TV number. One that had a number keeps it, and with it the code BarBox remembers.
number_tvs() {
  printf '%s\n--\n%s\n' "$1" "$2" | awk '
    $0 == "--" { chosen = 1; next }
    !chosen && NF == 2 { if ($2 == "-") lone = $1; else had[$2] = $1; next }
    chosen && NF && !seen[$1]++ { order[++n] = $1 }
    END {
      for (i = 1; i <= n; i++) if (order[i] in had) { number[i] = had[order[i]]; used[number[i]] = 1 }
      for (i = 1; i <= n; i++) if (!(i in number)) {
        if (lone != "" && !(lone in used)) k = lone; else { k = 1; while (k in used) k++ }
        number[i] = k; used[k] = 1
      }
      for (i = 1; i <= n; i++) print number[i], order[i]
    }' | sort -n
}

# A big number on every screen, in the same way BarBox is opened, so a screen that shows it will show BarBox too.
show_numbers() {
  number=0
  pids=
  while read -r name _; do
    number=$((number + 1))
    folder=$(profile "number-$number")
    page="data:text/html,<title>$number</title><body style='margin:0;height:100vh;display:grid;place-items:center;background:%23111;color:%23fff;font:700 60vh sans-serif'>$number"
    open_browser "$folder" "$(place_of "$name")" "$page" &
    pids="$pids $!"
  done <<LIST
$1
LIST
  sleep 8
  # shellcheck disable=SC2086
  kill $pids 2>/dev/null
  # shellcheck disable=SC2086
  wait $pids 2>/dev/null
  n=1
  while [ "$n" -le "$number" ]; do
    folder=$(profile "number-$n")
    end_browser "$folder"
    rm -rf "${folder:?}"
    n=$((n + 1))
  done
  # Nothing is left behind if the set-up stops here.
  rmdir "$(profiles)" "$data" 2>/dev/null
}

write_entries() {
  run="sh \"$data/player.sh\""
  cat > "$config/autostart/barbox-tv.desktop" <<ENTRY
[Desktop Entry]
Type=Application
Name=BarBox TV
Comment=Opens BarBox on the TVs at sign-in
Comment[da]=Åbner BarBox på fjernsynene ved login
Exec=$run start
X-GNOME-Autostart-enabled=true
ENTRY
  cat > "$apps/barbox-tv.desktop" <<ENTRY
[Desktop Entry]
Type=Application
Name=BarBox TV
Comment=Open BarBox on the TVs
Comment[da]=Åbn BarBox på fjernsynene
Exec=$run start
Icon=video-display
Categories=AudioVideo;
ENTRY
  cat > "$apps/barbox-tv-remove.desktop" <<ENTRY
[Desktop Entry]
Type=Application
Name=Remove BarBox TV
Name[da]=Fjern BarBox TV
Comment=Remove BarBox TV from this computer
Comment[da]=Fjern BarBox TV fra computeren
Exec=$run remove --ask
Terminal=true
Icon=edit-delete
Categories=AudioVideo;
ENTRY
}

# labwc, the desktop of Raspberry Pi OS, starts what its own file lists. The player's lock keeps a second start harmless.
labwc_line() {
  on_labwc || return 0
  file=$config/labwc/autostart
  mkdir -p "$config/labwc"
  drop_labwc_line
  {
    if [ ! -e "$file" ]; then
      echo '# barbox-tv start (new file)'
      # Without -m, labwc reads this file instead of the system's, so the system's is run from here.
      if [ -e /etc/xdg/labwc/autostart ] && ! ps -eo args 2>/dev/null | grep -q '[l]abwc.* -m'; then
        echo '. /etc/xdg/labwc/autostart'
      fi
    else
      echo '# barbox-tv start'
    fi
    echo "sh \"$data/player.sh\" start >/dev/null 2>&1 &"
    echo '# barbox-tv end'
  } > "$work/labwc"
  cat "$work/labwc" >> "$file"
}

summary() {
  title 'Det er gjort' 'Done'
  number=$(count_lines "$tvs")
  if [ "$number" = 1 ]; then
    say "- BarBox åbner på fjernsynet i fuld skærm med $(browser_name "$browser")." \
        "- BarBox opens on the TV in full screen with $(browser_name "$browser")."
  else
    say "- BarBox åbner på $number fjernsyn i fuld skærm med $(browser_name "$browser"). Hvert fjernsyn husker sin egen kode." \
        "- BarBox opens on $number TVs in full screen with $(browser_name "$browser"). Each TV remembers its own code."
  fi
  say '- Den åbner selv, når der er logget ind, og kommer igen, hvis den lukker.' \
      '- It opens by itself after sign-in and comes back if it closes.'
  say '- Skærm og computer holdes vågne, så længe BarBox er åben. Strømindstillingerne er ikke ændret.' \
      '- Screen and computer are kept awake while BarBox is open. Your power settings were not changed.'
  title 'Det skal I selv gøre' 'Left for you'
  say '1. Første gang viser hvert fjernsyn en kode. Godkend den med jeres telefon.' \
      '1. The first time, each TV shows a code. Approve it with your phone.'
  if [ -e /etc/rpi-issue ] || command -v raspi-config >/dev/null; then
    say '2. Lad computeren logge ind selv: sudo raspi-config, System Options, Auto Login.' \
        '2. Let the computer sign in by itself: sudo raspi-config, System Options, Auto Login.'
    say '3. En Raspberry Pi tænder selv, når strømmen kommer. Det skal I ikke gøre noget ved.' \
        '3. A Raspberry Pi starts by itself when the power comes back. Nothing to do.'
  else
    say '2. Lad computeren logge ind selv: Indstillinger, Brugere, Automatisk login. Hav ikke andet liggende på den.' \
        '2. Let the computer sign in by itself: Settings, Users, Automatic Login. Keep nothing else on it.'
    say '3. Lad den tænde, når strømmen kommer: i BIOS, ofte "Restore on AC Power Loss" = Power On.' \
        '3. Let it start when the power comes back: in the BIOS, often "Restore on AC Power Loss" = Power On.'
  fi
  if ! knows_desktop; then
    say '4. Slå selv pauseskærm og slumretilstand fra i computerens indstillinger. Vi kender ikke dette skrivebord.' \
        '4. Turn screen blanking and sleep off yourself in the settings. We do not know this desktop.'
  fi
  title 'Sådan lukker personalet BarBox' 'How staff close BarBox'
  say 'Tryk Alt+F4. BarBox kommer igen. Tryk Alt+F4 én gang til inden for 20 sekunder, så bliver den lukket.' \
      'Press Alt+F4. BarBox comes back. Press Alt+F4 once more within 20 seconds, and it stays closed.'
  say 'Åbn den igen fra programmenuen: BarBox TV. Fjern det hele: Fjern BarBox TV, samme sted.' \
      'Open it again from the applications menu: BarBox TV. Remove everything: Remove BarBox TV, same place.'
  echo
}

write_player() {
  cat > "$1" <<'BARBOX_TV_PLAYER'
#!/bin/sh
# BarBox TV: keeps BarBox open on this computer's TVs. Written by linux.sh; set up again to change it.
#
#   sh player.sh start    open BarBox on every TV and keep it open
#   sh player.sh stop     close it until the next sign-in
#   sh player.sh remove   remove BarBox TV from this computer
set -u

: "${HOME:?}"
data=${XDG_DATA_HOME:-$HOME/.local/share}/barbox-tv
config=${XDG_CONFIG_HOME:-$HOME/.config}
apps=${XDG_DATA_HOME:-$HOME/.local/share}/applications
state=${XDG_RUNTIME_DIR:-$data}/barbox-tv
address=${BARBOX_TV_ADDRESS:-https://tv.barbox.dk/}

# Two closes within this long mean that somebody wants out: the 20 seconds people are told, and the time it takes
# BarBox to come back.
CLOSE_AGAIN=25

case "${LC_ALL:-${LC_MESSAGES:-${LANG:-}}}" in da*) danish=yes ;; *) danish=no ;; esac
say() { if [ "$danish" = yes ]; then printf '%s\n' "$1"; else printf '%s\n' "$2"; fi; }
title() { echo; say "$1" "$2"; }
note() { printf '%s %s\n' "$(date '+%Y-%m-%d %H:%M:%S')" "$*" >> "$data/log" 2>/dev/null; }
has_terminal() { ( : </dev/tty ) 2>/dev/null; }
count_lines() { if [ -z "$1" ]; then echo 0; else printf '%s\n' "$1" | grep -c .; fi; }
setting() { sed -n "s/^$1=//p" "$data/settings" 2>/dev/null; }

# ---- The browser ----------------------------------------------------------------------------------------------------

find_browser() {
  for name in google-chrome-stable google-chrome microsoft-edge-stable microsoft-edge chromium chromium-browser /snap/bin/chromium; do
    command -v "$name" && return 0
  done
  return 1
}

browser_kind() { case "$1" in *chrome*) echo chrome ;; *edge*) echo edge ;; *) echo chromium ;; esac; }
browser_name() { case "$(browser_kind "$1")" in chrome) echo 'Google Chrome' ;; edge) echo 'Microsoft Edge' ;; *) echo 'Chromium' ;; esac; }

# Ubuntu's Chromium is a snap, also behind /usr/bin/chromium-browser. A snap may not write in hidden folders of the home.
is_snap() {
  case "$1" in /snap/*) return 0 ;; esac
  case "$(readlink -f "$1")" in /snap/* | /usr/bin/snap) return 0 ;; esac
  head -c 4096 "$1" 2>/dev/null | grep -aq '/snap/bin/'
}

profiles() { if is_snap "$browser"; then echo "$HOME/snap/chromium/common/barbox-tv"; else echo "$data/profiles"; fi; }
# One folder for each TV and kind of browser: they do not read each other's.
profile() { echo "$(profiles)/$(browser_kind "$browser")-$1"; }

# open_browser <profile folder> <place, or -> <address>. Becomes the browser, so call it with & and keep the number.
open_browser() {
  folder=$1 place=$2 page=$3
  mkdir -p "$folder"
  set -- "--user-data-dir=$folder" --no-first-run --no-default-browser-check --noerrdialogs \
    --hide-crash-restore-bubble --autoplay-policy=no-user-gesture-required --disable-features=Translate \
    --password-store=basic
  if [ "$place" != - ]; then
    # Aimed at the middle of the screen, as a small window: full screen then takes the screen the window is on.
    # A Wayland window may not choose its place, an X11 one may, so BarBox runs as X11 when the screen matters.
    set -- "$@" "--window-position=$(middle "$place")" --window-size=400,300 --ozone-platform=x11 --force-device-scale-factor=1
  fi
  # Edge's --kiosk is always InPrivate and forgets the code, so Edge gets an app window in full screen instead.
  case "$(browser_kind "$browser")" in
    edge) set -- "$@" --start-fullscreen "--app=$page" ;;
    *) set -- "$@" --kiosk "$page" ;;
  esac
  exec "$browser" "$@" >/dev/null 2>&1 </dev/null 9>&-
}

middle() {
  # shellcheck disable=SC2086
  set -- $1
  echo "$(($1 + $3 / 2 - 200)),$(($2 + $4 / 2 - 150))"
}

# The browser of one profile, whoever started it: not its helpers, which carry --type. Chrome with a window on the screen
# writes its own command line anew with spaces between the words, so both that and the usual zero bytes are read.
browsers_of() {
  # The words come on standard input, or grep would find itself.
  # shellcheck disable=SC2062
  printf '%s\n' "--user-data-dir=$1" | grep -laF -f - /proc/[0-9]*/cmdline 2>/dev/null | while read -r file; do
    case "$(cat "$file" 2>/dev/null | tr '\0' ' ') " in
      *' --type='*) ;;
      *"--user-data-dir=$1 "*) file=${file#/proc/}; echo "${file%/cmdline}" ;;
    esac
  done
}

end_browser() {
  for round in 1 2 3 4 5 6 7; do
    pids=$(browsers_of "$1")
    [ -n "$pids" ] || return 0
    # Asked nicely first: a browser that closes by itself saves the code it was just given.
    # shellcheck disable=SC2086
    if [ "$round" = 1 ]; then kill $pids 2>/dev/null; elif [ "$round" = 6 ]; then kill -9 $pids 2>/dev/null; fi
    sleep 1
  done
}

# After a power cut the browser's own files say that it crashed, and that it may still be open.
tidy_profile() {
  end_browser "$1"
  rm -f "$1/SingletonLock" "$1/SingletonSocket" "$1/SingletonCookie"
  if [ -f "$1/Default/Preferences" ]; then
    sed -i 's/"exit_type":"[^"]*"/"exit_type":"Normal"/; s/"exited_cleanly":false/"exited_cleanly":true/' "$1/Default/Preferences"
  fi
}

# Whether BarBox can be reached. With nothing to ask with, it is taken to be.
online() {
  if command -v curl >/dev/null; then curl -s -o /dev/null --max-time 4 "$address"
  elif command -v wget >/dev/null; then wget -q -O /dev/null -T 4 -t 1 "$address"
  fi 9>&- </dev/null
}

# ---- The screens ----------------------------------------------------------------------------------------------------

# A question to the desktop, which may be too busy to answer: BarBox must not wait for it.
ask() { if command -v timeout >/dev/null; then timeout 5 "$@"; else "$@"; fi 9>&- 2>/dev/null </dev/null; }

# "<name> <x> <y> <width> <height>" for each screen; mirrored screens count as one.
screens() {
  [ -n "${DISPLAY:-}" ] && command -v xrandr >/dev/null || return 0
  ask xrandr --current --listactivemonitors |
    sed -n 's|^ *[0-9][0-9]*: +\{0,1\}\*\{0,1\}\([^ ]*\) \([0-9]*\)/[0-9]*x\([0-9]*\)/[0-9]*+\(-\{0,1\}[0-9]*\)+\(-\{0,1\}[0-9]*\) .*|\1 \4 \5 \2 \3|p' |
    awk '!seen[$2 " " $3]++'
}

# Where the screen with this name is now: "<x> <y> <width> <height>", or nothing when it is off or unplugged.
place_of() { screens | awk -v name="$1" '$1 == name { print $2, $3, $4, $5; exit }'; }

# Where the browser with this process number has its window: "<x> <y> <width> <height>". Nothing when it cannot be seen,
# which needs xprop and xwininfo; most desktops have them.
window_of() {
  command -v xprop >/dev/null && command -v xwininfo >/dev/null || return 0
  for window in $(ask xprop -root _NET_CLIENT_LIST | sed -n 's/.*# //p' | tr -d ','); do
    [ "$(ask xprop -id "$window" _NET_WM_PID | sed -n 's/.* = //p')" = "$1" ] || continue
    ask xwininfo -id "$window" | awk '/Absolute upper-left X/ { x = $NF } /Absolute upper-left Y/ { y = $NF } /Width:/ { w = $NF } /Height:/ { h = $NF } END { if (h) print x, y, w, h }'
    return 0
  done
}

# Whether the middle of a window is on a screen.
is_on() {
  echo "$1 $2" | awk '{ x = $1 + $3 / 2; y = $2 + $4 / 2; exit !(x >= $5 && x < $5 + $7 && y >= $6 && y < $6 + $8) }'
}

# ---- The desktop ----------------------------------------------------------------------------------------------------

desktop() { printf '%s' "${XDG_CURRENT_DESKTOP:-}" | tr '[:upper:]' '[:lower:]'; }
on_labwc() { case "$(desktop)" in *labwc*) return 0 ;; esac; ps -eo comm 2>/dev/null | grep -qx labwc; }
on_x11() { [ -n "${DISPLAY:-}" ] && [ -z "${WAYLAND_DISPLAY:-}" ]; }
knows_desktop() { case "$(desktop)" in *gnome* | *kde* | *lxde*) return 0 ;; esac; on_labwc; }

# GNOME starts in its overview, where BarBox is only a small picture among others. This closes the overview.
leave_overview() {
  case "$(desktop)" in *gnome*) ;; *) return 0 ;; esac
  command -v gdbus >/dev/null || return 0
  ask gdbus call --session --dest org.gnome.Shell --object-path /org/gnome/Shell \
    --method org.freedesktop.DBus.Properties.Set org.gnome.Shell OverviewActive '<false>' >/dev/null
}

# Runs the player again inside the desktop's own "do not sleep" programs. They let go by themselves when it ends, so
# no power setting is ever changed.
stay_awake() {
  [ -z "${BARBOX_TV_AWAKE:-}" ] || return 0
  set -- sh "$data/player.sh" start
  why='BarBox is on the TV'
  if systemd-inhibit --what=idle:sleep --mode=block --who='BarBox TV' --why="$why" true 2>/dev/null; then
    set -- systemd-inhibit --what=idle:sleep --mode=block --who='BarBox TV' --why="$why" "$@"
  fi
  case "$(desktop)" in
    *gnome*) if gnome-session-inhibit --inhibit idle:suspend --reason "$why" true 2>/dev/null; then
        set -- gnome-session-inhibit --inhibit idle:suspend --reason "$why" "$@"
      fi ;;
    *kde*) if kde-inhibit --power --screenSaver true 2>/dev/null; then set -- kde-inhibit --power --screenSaver "$@"; fi ;;
  esac
  BARBOX_TV_AWAKE=1
  export BARBOX_TV_AWAKE
  exec "$@"
}

# X11 blanks the screen by itself. What it was set to is put back when BarBox closes, and at the next sign-in anyway.
x11_blanking_off() {
  on_x11 && command -v xset >/dev/null || return 0
  was=$(xset q 2>/dev/null) || return 0
  blank_after=$(printf '%s\n' "$was" | sed -n 's/^ *timeout: *\([0-9]*\) *cycle: *\([0-9]*\).*/\1 \2/p')
  if printf '%s\n' "$was" | grep -q 'DPMS is Enabled'; then dpms=+dpms; else dpms=-dpms; fi
  xset s off -dpms 2>/dev/null
}
x11_blanking_back() {
  [ -n "${blank_after:-}" ] || return 0
  # shellcheck disable=SC2086
  xset s $blank_after "$dpms" 2>/dev/null
}

# ---- Keeping BarBox open --------------------------------------------------------------------------------------------

start_player() {
  if [ ! -f "$data/settings" ] || [ ! -f "$data/tvs" ]; then
    say 'BarBox TV er ikke sat op her.' 'BarBox TV is not set up here.'
    return 1
  fi
  mkdir -p "$state"
  exec 9>>"$state/lock"
  # A player that is just closing gets a moment to finish.
  tries=0
  while command -v flock >/dev/null && ! flock -n 9; do
    tries=$((tries + 1))
    if [ "$tries" -gt 8 ]; then say 'BarBox er allerede åben.' 'BarBox is already open.'; return 0; fi
    sleep 1
  done
  if [ -z "${BARBOX_TV_AWAKE:-}" ]; then
    exec 9>&-
    stay_awake
  fi
  echo "$$" > "$state/pid"
  rm -f "$state/closed"
  if [ -f "$data/log" ] && [ "$(wc -c < "$data/log")" -gt 100000 ]; then rm -f "$data/log"; fi
  browser=$(setting browser)
  address=$(setting address)
  # The browser may have been replaced by another since the set-up.
  if ! command -v "$browser" >/dev/null; then browser=$(find_browser) || { note 'no browser'; return 1; }; fi

  x11_blanking_off
  keepers=
  trap 'close_all' TERM INT HUP
  while read -r number screen; do
    [ -n "$screen" ] || continue
    keep_open "$number" "$screen" &
    keepers="$keepers $!"
  done < "$data/tvs"
  note "started, TVs:$(tr '\n' ',' < "$data/tvs")"
  # On the Raspberry Pi's desktop swayidle turns the screen off and does not ask whether anybody is watching. Ended for
  # this session only; it is back at the next sign-in unless BarBox opens again.
  while :; do
    if on_labwc; then pkill -u "$(id -u)" -x swayidle 2>/dev/null; fi
    sleep 10 9>&- &
    wait $!
  done
}

close_all() {
  trap '' TERM INT HUP
  # shellcheck disable=SC2086
  kill $keepers 2>/dev/null
  # shellcheck disable=SC2086
  wait $keepers 2>/dev/null
  x11_blanking_back
  note 'stopped'
  rm -f "$state/pid"
  exit 0
}

# One TV: opens BarBox on its screen, and again every time it goes away.
keep_open() {
  number=$1 screen=$2
  folder=$(profile "$number")
  pid='' failures=0 misplaced=0
  trap 'end_browser "$folder"; exit 0' TERM INT HUP
  while :; do
    player_lives
    place=-
    if [ "$screen" != - ]; then
      place=$(place_of "$screen")
      # A TV that is off has no screen. Opening anyway would cover another TV.
      if [ -z "$place" ]; then rest 5; continue; fi
    fi
    tidy_profile "$folder"
    # Chrome tries again by itself when it opened before the network was there. Edge stays on its error page.
    offline=no
    if [ "$(browser_kind "$browser")" = edge ] && ! online; then offline=yes; fi
    opened=$(date +%s)
    open_browser "$folder" "$place" "$address" &
    pid=$!
    watch_browser
    why=$?
    [ "$why" = 0 ] || end_browser "$folder"
    wait "$pid"
    code=$?
    lived=$(($(date +%s) - opened))
    case "$why" in
      1) note "TV $number: its screen changed"; failures=0 misplaced=0; continue ;;
      3) note "TV $number: the network is there now, opened again"; continue ;;
      2) note "TV $number: opened on another screen, trying again"; misplaced=$((misplaced + 1)); continue ;;
    esac
    note "TV $number: closed after $lived s, code $code"

    if [ "$code" = 0 ] && [ "$lived" -ge 3 ]; then
      # Whichever TV it was: with several, the second Alt+F4 may land on another one than the first.
      last=$(cat "$state/closed" 2>/dev/null || echo 0)
      now=$(date +%s)
      echo "$now" > "$state/closed"
      if [ $((now - last)) -le "$CLOSE_AGAIN" ]; then
        note "TV $number: closed twice, staying closed"
        kill "$$"
        rest 60
      fi
      failures=0
      rest 1
      continue
    fi
    # One that cannot stay open is tried less often, so the computer is not kept busy with it.
    if [ "$lived" -lt 10 ]; then failures=$((failures + 1)); else failures=0; fi
    if [ "$failures" -gt 5 ]; then rest 30; else rest 2; fi
  done
}

# A TV does not go on by itself when the player was ended by force.
player_lives() { kill -0 "$$" 2>/dev/null || { end_browser "$folder"; exit 1; }; }

# Returns 0 when the browser has gone, 1 when its screen has (moved, turned off, or back with another size), 2 when the
# browser is on another TV than its own, and 3 when it was opened without a network that is there now. The wrong TV is
# tried three times: at sign-in a desktop may not be ready yet.
watch_browser() {
  changes=0 looks=0 right=0
  while kill -0 "$pid" 2>/dev/null; do
    rest 2
    player_lives
    looks=$((looks + 1))
    # Only while it opens: after that the overview is somebody who wants to do something.
    [ "$looks" -gt 6 ] || leave_overview
    if [ "$offline" = yes ] && online; then return 3; fi
    [ "$screen" != - ] || continue
    # Two looks in a row, because a TV that is turned on may flicker between sizes.
    if [ "$(place_of "$screen")" = "$place" ]; then changes=0; else changes=$((changes + 1)); fi
    [ "$changes" -lt 2 ] || return 1
    # Looked at until it has been seen in its place twice: small first, and then in full screen.
    if [ "$right" -lt 2 ] && [ "$looks" -le 30 ] && [ "$changes" = 0 ]; then
      window=$(window_of "$pid")
      if [ -z "$window" ]; then continue; fi
      if is_on "$window" "$place"; then right=$((right + 1)) misplaced=0; continue; fi
      [ "$misplaced" -ge 3 ] || return 2
      right=2
      note "TV $number: this desktop puts BarBox on another screen"
    fi
  done
  return 0
}

# A sleep that a signal can end.
rest() { sleep "$1" 9>&- & wait $!; }

stop_player() {
  if [ -f "$state/pid" ]; then
    player=$(cat "$state/pid")
    if cat "/proc/$player/cmdline" 2>/dev/null | tr '\0' ' ' | grep -qF "$data/player.sh start"; then
      kill "$player" 2>/dev/null
      for _ in 1 2 3 4 5 6 7 8 9 10; do kill -0 "$player" 2>/dev/null || break; sleep 1; done
      kill -9 "$player" 2>/dev/null
    fi
    rm -f "$state/pid"
  fi
  # Whatever a player that was itself ended by force has left behind.
  browser=${browser:-$(setting browser)}
  while read -r number _; do
    [ -n "$number" ] && end_browser "$(profile "$number")"
  done < "$data/tvs"
}

# ---- Removing it ----------------------------------------------------------------------------------------------------

drop_labwc_line() {
  file=$config/labwc/autostart
  grep -qs '^# barbox-tv start' "$file" || return 0
  new=$(grep -c '^# barbox-tv start (new file)' "$file")
  kept=$(sed '/^# barbox-tv start/,/^# barbox-tv end/d' "$file")
  if [ -z "$kept" ] && [ "$new" -gt 0 ]; then rm -f "$file"; else printf '%s\n' "$kept" > "$file"; fi
}

remove() {
  if [ ! -e "$data/player.sh" ] && [ ! -e "$config/autostart/barbox-tv.desktop" ]; then
    say 'BarBox TV er ikke på denne computer. Der er ikke ændret noget.' \
        'BarBox TV is not on this computer. Nothing was changed.'
    return 0
  fi
  # The line people paste says what it does; the entry in the menu may be opened by mistake, and asks.
  if [ "${1:-}" = --ask ] && has_terminal; then
    say 'Fjern BarBox TV fra denne computer? Fjernsynene skal have en ny kode, hvis I vil bruge den igen. (j/n)' \
        'Remove BarBox TV from this computer? The TVs need a new code if you want to use it again. (y/n)'
    read -r answer </dev/tty || answer=n
    case "$answer" in [jJyY]*) ;; *) say 'Der er ikke ændret noget.' 'Nothing was changed.'; return 0 ;; esac
  fi
  browser=$(setting browser)
  [ -f "$data/tvs" ] && stop_player
  drop_labwc_line
  rm -f "$config/autostart/barbox-tv.desktop" "$apps/barbox-tv.desktop" "$apps/barbox-tv-remove.desktop"
  rm -rf "${data:?}" "${state:?}" "${HOME:?}/snap/chromium/common/barbox-tv"
  say 'BarBox TV er fjernet. Fjern også fjernsynene under Skærme i BarBox.' \
      'BarBox TV is removed. Remove the TVs under Screens in BarBox too.'
}

if [ -z "${BARBOX_TV_LIBRARY:-}" ]; then
  case "${1:-}" in
    start) start_player ;;
    stop) stop_player ;;
    remove) remove "${2:-}" ;;
    *) echo 'sh player.sh start | stop | remove' >&2; exit 2 ;;
  esac
fi
BARBOX_TV_PLAYER
}

{ setup "$@"; }
