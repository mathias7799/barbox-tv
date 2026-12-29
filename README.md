# BarBox TV

Turns a computer you already own into a player for the TVs in your bar. The computer opens [BarBox](https://barbox.dk/)
in full screen on each TV, by itself, every evening.

It is free, it installs nothing, and it can be removed again with one line.

> **Status: first version.** The Linux script is tested with stand-ins and with a real browser on made-up screens, not
> yet on a real bar's computer. The Windows script has not been run on Windows yet.
> **The two lines below are not switched on yet**: `tv.barbox.dk/windows` and `tv.barbox.dk/linux` come when the tests pass.

## Set up

Connect the computer to the TV with HDMI, sign in as the user that will be signed in every evening, and paste one line.

**Windows 10 or 11**: open PowerShell the ordinary way, not as administrator.

```powershell
irm https://tv.barbox.dk/windows | iex
```

**Linux and Raspberry Pi OS** (with a desktop): open a terminal.

```sh
curl -fsSL https://tv.barbox.dk/linux | sh
```

You need a browser. Windows always has one (Edge); Google Chrome is used when it is there. On Linux, get
[Google Chrome](https://www.google.com/chrome/), or on a Raspberry Pi run `sudo apt install chromium`.

With more than one screen you are asked which of them are TVs for BarBox. On Windows the question stands on each screen
in turn; on Linux each screen shows a number for 8 seconds.

Run the line again whenever something has changed: another TV, another browser. Each TV keeps its code.

### Two things only you can do

- **Automatic sign-in.** Windows: Microsoft's own [Autologon](https://learn.microsoft.com/sysinternals/downloads/autologon).
  Raspberry Pi: `sudo raspi-config`, System Options, Auto Login. Other Linux: Settings, Users, Automatic Login. Anybody
  who can reach the computer can then use it, so keep nothing else on it.
- **Starting after a power cut.** In the computer's BIOS, often called *Restore on AC Power Loss*: Power On. A Raspberry
  Pi does it by itself.

## Every day

| | |
| --- | --- |
| Close BarBox | Press **Alt+F4**. BarBox comes back, in case it was a mistake. Press **Alt+F4** again within 20 seconds, and it stays closed until the next sign-in |
| Open it again | **BarBox TV** on the desktop (Windows) or in the applications menu |
| Remove everything | **Remove BarBox TV** in the menu, or the line below |

```powershell
& ([scriptblock]::Create((irm https://tv.barbox.dk/windows))) -Remove
```

```sh
curl -fsSL https://tv.barbox.dk/linux | sh -s -- --remove
```

The TVs then need a new code if you set BarBox up again. Remove them under Screens in BarBox too.

## What it changes on the computer

Only files in your own user folder. No administrator, no password, no change to Defender, the firewall, updates, the
execution policy or your power settings.

**Windows**

| | |
| --- | --- |
| `%LOCALAPPDATA%\BarBox TV\` | the player (`player.ps1`), its settings, a small log, and a browser profile for each TV |
| Startup folder | a shortcut that starts the player at sign-in |
| Desktop and Start menu | *BarBox TV*, and in the Start menu *Remove BarBox TV* |

**Linux**

| | |
| --- | --- |
| `~/.local/share/barbox-tv/` | the player (`player.sh`), its settings, a small log, and a browser profile for each TV |
| `~/.config/autostart/barbox-tv.desktop` | starts the player at sign-in |
| `~/.local/share/applications/` | *BarBox TV* and *Remove BarBox TV* in the menu |
| `~/.config/labwc/autostart` | only on labwc, the Raspberry Pi's desktop: a marked block that starts the player |
| `~/snap/chromium/common/barbox-tv/` | only with Ubuntu's Chromium, which may not write elsewhere: the browser profiles |

**While BarBox is open**, and not after:

- Screen and computer are kept awake. Windows: `SetThreadExecutionState`, and the screen saver is held off. Linux:
  `systemd-inhibit`, `gnome-session-inhibit` or `kde-inhibit`; on X11 `xset`; on labwc `swayidle` is ended until the next
  sign-in.
- The browser runs with a profile of its own, without the "restore pages" question, and may play sound without a click.
- A browser that goes away is opened again after 1 to 3 seconds. One that cannot stay open is tried every 30 seconds.
- With more than one screen, each TV keeps its own. A TV that is off is waited for, and BarBox never opens on another
  TV instead. If a window lands on the wrong TV it is moved (Windows) or opened again (Linux), three times at most.

Chrome runs with `--kiosk`. Edge does not: its kiosk mode is
[always InPrivate](https://learn.microsoft.com/deployedge/microsoft-edge-configure-kiosk-mode) and would forget the code
every day, so Edge gets `--app` with `--start-fullscreen`.

## Known limits

- Chrome from Flatpak is not found. Use the one from google.com.
- On Linux with more than one screen, `xrandr` is needed (`sudo apt install x11-xserver-utils`), and BarBox runs as an X11
  window, because a Wayland window may not choose its screen.
- Alt+F4 is the desktop's own key for closing a window. If yours uses another, use that one.
- A code approved less than 30 seconds before the power goes may have to be approved again.
- Windows in S mode does not run PowerShell. A company's policy may forbid scripts; the set-up then says so and removes
  itself.
- Two screens that swap names, as when the cables are moved, swap TVs. Run the line again.

## Tests

```sh
sh tests/linux.test.sh dash          # stand-ins for browser, screens and desktop; also bash and "busybox sh"
node tests/linux-browser.test.mjs    # a real browser, headless, on two made-up screens
```

```powershell
powershell -NoProfile -ExecutionPolicy RemoteSigned -File tests\windows.tests.ps1 -Browsers
```

They work in a folder of their own and touch nothing of yours. `BARBOX_TV_ADDRESS` opens another address than
`https://tv.barbox.dk/`, for trying things out.

## Turning the TVs on and off (first version)

> **Not tried on real TVs yet.** Written from what others have documented, and tested against stand-ins. There is no
> finished file to fetch either: it is built from this folder.

`barbox-tv` is a small program of its own, in Go. It turns the bar's TVs on and off and switches their input over the bar's
own network: **LG** (webOS) and **Google TV / Android TV**. It is one file, installs nothing and listens to nothing. It is not
connected to BarBox yet, so it is used from the command line, in Danish or English like the computer.

```sh
go build -trimpath -ldflags="-s -w" ./cmd/barbox-tv    # needs Go 1.26 or newer

barbox-tv find                                   # looks for TVs, only when you ask
barbox-tv pair 192.168.1.20 --name "Above the bar"    # stand in front of the TV: say yes, or type its code
barbox-tv off 1
barbox-tv on 1
barbox-tv input 1                                # shows the inputs
barbox-tv input 1 "HDMI 2"
barbox-tv volume 1 up                            # up, down, mute, unmute, 0-100
barbox-tv status 1
barbox-tv list                                   # and: name, forget
```

| | LG | Google TV |
| --- | --- | --- |
| Pairing | Say yes on the TV | Type the TV's code on the computer |
| On | Wake on LAN. Turn it on in the TV's menu first: *Mobile TV On*, *Turn On Via Wi-Fi*, or on the newest *IP control settings*. A cable is safer than Wi-Fi | Only while the TV's network stays on. TCL needs *Screenless service* |
| Input | The TV's own list, with the names you gave them | HDMI 1 to 4. The TV does not say whether it obeyed |
| Volume | Yes, also to a number | Up, down, mute |

**What it does and does not do**

- It talks to addresses on private networks only, never to the internet, and follows no redirects.
- The TV's certificate is remembered at pairing. If another shows up, nothing is sent, and you are told. An old LG without
  encryption can be paired too; you are told that as well.
- The keys are in `~/.config/barbox-tv/tvs.json`, on Windows `%AppData%\barbox-tv\tvs.json`, readable by you only. Delete the
  folder to remove everything.
- When the router has given a TV a new address, `barbox-tv find` recognises it and corrects the list.
- Windows warns about programs that are not signed, and this one is not.

```sh
go vet ./... && go test -race ./...    # stand-ins on this computer only; nothing on your network is contacted
```

How it is made and where the facts come from: [docs/DESIGN.md](docs/DESIGN.md). `barbox-tv licences` shows the licences of
what is built in.

MIT licence.
