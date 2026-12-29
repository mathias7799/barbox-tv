# BarBox TV

Turns a computer you already own into a player for the TVs in your bar. The computer opens [BarBox](https://barbox.dk/)
in full screen on each TV, by itself, every evening.

It is free, it installs nothing, and it can be removed again with one line.

> **Status: first version.** Both scripts are tested automatically on real Windows and Linux desktops with real browsers
> ([what and how](#tests)), not yet on a real bar's computer with real TVs.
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
- A browser that goes away is opened again after about 3 seconds. One that cannot stay open is tried every 30 seconds.
- When it opens, BarBox comes in front: on Windows of the taskbar and other windows, on GNOME of the overview it starts in.
- On Windows, a BarBox that has been minimized or out of full screen for a minute is opened again.
- If the network comes later than the computer, BarBox appears when it is there.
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
- On Linux, messages from the desktop itself may show on top of BarBox. Turn on *Do Not Disturb*.
- Edge says for a few seconds how to leave full screen, each time it opens. Chrome does not.
- Two screens that swap names, as when the cables are moved, swap TVs. Run the line again.

## Tests

Every change is tested on GitHub's computers, on

- **Windows** with Windows PowerShell 5.1, first with Chrome, then with Chrome hidden so Edge is used: the lines people paste, full
  screen with nothing on top, sound, sleep held off, Alt+F4 once and twice, a crash, a sign-in with a late network, the code
  remembered, and everything as before after the removal. These computers have one screen, so several TVs on Windows is
  only tested in parts.
- **labwc**, the Raspberry Pi's desktop, **GNOME** and an older **X11** desktop, each with two screens and a real browser: the
  same, and on labwc a TV that is turned off and on again.
- **dash, bash and busybox sh** with stand-ins for everything, and a download that breaks off anywhere.

```sh
sh tests/linux.test.sh dash          # stand-ins for browser, screens and desktop; also bash and "busybox sh"
node tests/linux-browser.test.mjs    # a real Chrome, headless, on two made-up screens
sh tests/linux-desktop.sh labwc      # a real desktop, for a test computer; also gnome and x11
```

```powershell
powershell -NoProfile -ExecutionPolicy RemoteSigned -File tests\windows.tests.ps1
powershell -NoProfile -ExecutionPolicy RemoteSigned -File tests\windows-real.ps1 -ThrowAway   # only on a test computer
```

All but the last work in a folder of their own and touch nothing of yours. `BARBOX_TV_ADDRESS` opens another address than
`https://tv.barbox.dk/`, for trying things out.

Next: a small program that turns the TVs on and off and switches their input. See [docs/DESIGN.md](docs/DESIGN.md).

MIT licence.
