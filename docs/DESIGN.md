# Design: controlling the bar's TVs

A small program on the bar's own computer that turns TVs on and off and switches them between football and BarBox, told
to by the staff from BarBox's bar screen. Written 29 December 2026. Step 1 of the order of work is built, and not yet tried
on a real TV; see *What is built* at the end.

What is marked **(check)** comes from one source or none and must be tried on a real TV before it is promised.

## The choice in short

1. **One program in Go**, one file for each system, nothing to install.
2. **It connects out to BarBox itself**, as a helper the owner has approved with a code. The TV page takes no part.
3. **Brands in this order:** LG, then Google TV (which covers most Sony, Philips and TCL sets), then Samsung.
4. **On a Raspberry Pi, HDMI-CEC first:** the cable that shows BarBox can also turn the TV on and pick its input.

## The brands

| | Protocol | Pairing | On | Off | Input | Volume | Years |
| --- | --- | --- | --- | --- | --- | --- | --- |
| **LG webOS** | SSAP, JSON over WebSocket, port 3000, or 3001 with TLS | Accept on the TV; it gives a key to keep | Wake on LAN | yes | yes, by input id | yes | webOS 2 and up; Wake on LAN from webOS 3 (2016) |
| **Google TV, Android TV** | Android TV Remote v2, protobuf over TLS, port 6467 to pair and 6466 to use | A code on the TV; our own certificate is then known | A key, while the TV's network stays on | A key | Keys HDMI 1 to 4 exist; whether a set obeys varies **(check)** | keys | Sets with the Android TV Remote Service |
| **Samsung Tizen** | Remote keys over WebSocket, port 8002 with TLS (8001 on older) | Accept on the TV; it gives a token | Wake on LAN | A key that toggles | Weak, see below | keys | 2016 and up |
| **Sony Bravia** | REST, `http://<tv>/sony/...` | A key the owner types on the TV and here | Wake on LAN, then `setPowerStatus` | `setPowerStatus` | `setPlayContent`, `extInput:hdmi?port=2` | `setAudioVolume` | Bravia with "IP control" in its menu |
| **Philips** | JointSpace, HTTPS port 1926 (v6), HTTP 1925 (older) | A code on the TV | Depends on the model | yes | Not in newer versions of the API | yes | About 2015 and up |
| **HDMI-CEC** | The HDMI cable itself | None | yes | yes | To the computer's own input only | rarely | Most sets with HDMI; the computer must have it |
| **HDMI matrix** | Text over TCP, another for each maker | None | no | no | This is what it does | no | |

Traps and sources for each:

**LG.** *LG Connect Apps* and Wake on LAN must be on in the TV's menu; the names have changed over the years. A TV in deep
standby answers only Wake on LAN. The input ids are asked for (`getExternalInputList`), not guessed. There is a second
protocol, *IP Control* on port 9761, with a code from a hidden menu; not needed.
Sources: [Home Assistant](https://www.home-assistant.io/integrations/webostv/),
[aiowebostv](https://github.com/home-assistant-libs/aiowebostv) (Apache-2.0),
[lgtv2](https://github.com/hobbyquaker/lgtv2) (MIT).

**Google TV.** One protocol for many makers, the same one Google's own phone app uses. Some sets leave the network when
they are turned off and cannot be woken this way; TCL needs *Screenless service* on. Use the separate WAKEUP and SLEEP
keys, not POWER, which toggles **(check)**.
Sources: [androidtvremote2](https://github.com/tronikos/androidtvremote2) (Apache-2.0),
[Home Assistant](https://www.home-assistant.io/integrations/androidtv_remote/),
[Android's key codes](https://developer.android.com/reference/android/view/KeyEvent).

**Samsung.** The hardest. The power key toggles, so the state is read first. Home Assistant offers only "TV" and "HDMI"
as sources; `KEY_HDMI1` to `4` are reported to do nothing on some sets. From 2020 there is *IP Control* on port 1516, which
can set the input, but Samsung's own list says that its commands are for authorised partners. The other way, SmartThings,
goes through Samsung's cloud with the bar's own account; not for the first version. Newer sets ask for permission each
time until *First Time Only* is chosen. Sets refuse connections from another network than their own. Ethernet with a
soundbar on ARC is reported to break Wake on LAN.
Sources: [Home Assistant](https://www.home-assistant.io/integrations/samsungtv/),
[openHAB](https://www.openhab.org/addons/bindings/samsungtv.html),
[Samsung's command list, 2023](https://image-us.samsung.com/SamsungUS/samsungbusiness/resources/pdfs/ip-command-list/IP-Command-List_2023.pdf),
[samsung-tv-ws-api](https://github.com/xchwarze/samsung-tv-ws-api) (**LGPL-3.0**: read for facts, copy nothing).

**Sony.** The best documented, and the maker's own. The key travels unencrypted on the bar's network, so it must be one that
is used for nothing else. In Normal mode Wake on LAN starts the set but not the picture; `setPowerStatus` does.
Source: [Sony's REST API](https://pro-bravia.sony.net/remote-display-control/rest-api/guide/). Written for the
professional sets; on living-room sets **(check)**, or use Google TV's protocol there.

**Philips.** Sets with Google TV are best reached as Google TV. JointSpace is left for older ones.
Sources: [Home Assistant](https://www.home-assistant.io/integrations/philips_js/),
[ha-philipsjs](https://github.com/danielperna84/ha-philipsjs) (MIT), [pylips](https://github.com/eslavnov/pylips) (MIT).

**HDMI-CEC.** The Raspberry Pi has it. Most mini PCs do not **(check each model we recommend)**; a USB adapter such as
Pulse-Eight adds it. It answers "turn on and show BarBox" for one TV with no pairing and no network, but it cannot pick the
football box's input for sure.
Sources: [Linux kernel](https://docs.kernel.org/admin-guide/media/cec.html),
[cec-ctl](https://manpages.debian.org/testing/v4l-utils/cec-ctl.1.en.html). The kernel's header is also under BSD-3-Clause,
so Go can use the device directly; cec-ctl's own code is not copied.

**HDMI matrix.** For "football on TVs 1 to 3, BarBox on 4" one box does it for any TV. There is no common language: TESmart
uses port 5000 with lines such as `MT00SW0102NT`, DVDO telnet on port 23, and none that we saw asks for a password. Support one
model we also recommend buying, not "matrices".
Sources: [TESmart](https://support.tesmart.com/hc/ja/article_attachments/22587192315161),
[DVDO](https://cdn.shopify.com/s/files/1/0504/2559/4050/files/API_Command_Set_DVDO-Matrix-44-Mini_V1.0.0.pdf).

**Wake on LAN** only reaches the TV's own network, and is unreliable over Wi-Fi: recommend a cable to the TV. It never
answers, so the program looks for the TV afterwards and says "it did not turn on" after 20 seconds. A TV on the guest Wi-Fi
cannot be reached at all; that should be the first thing the set-up checks.

## The language: Go

- One file with nothing beside it, for Windows, Linux and Raspberry Pi (64 and 32 bit), all built on one computer.
- TLS, HTTP, UDP and JSON are in its standard library. One library is needed, a WebSocket client:
  [coder/websocket](https://github.com/coder/websocket) (ISC, no dependencies of its own).
- Rust gives a smaller file for more work on each system. Node or Python needs something installed, or a file ten times the size.

A trap that is not about language: an unsigned program is met with a warning by Windows, and programs in Go are sometimes
taken for a virus. Signing costs money every year and should be decided before bars are asked to run it.

## How it is told what to do

BarBox is on the internet, the TVs are on the bar's own network. Something on the bar's network must carry the message.

| | (a) The program connects to BarBox | (b) The TV page passes it on to `127.0.0.1` |
| --- | --- | --- |
| Works when BarBox is closed on the TV, or the TV is off | yes | no, and that is just when a TV is to be turned on |
| Chrome's rules | not concerned | A public page needs the person's permission to reach this computer: since Chrome 142, and from 147 for WebSockets too. The question appears on a TV with no keyboard. Only an administrator can answer it beforehand (`LoopbackNetworkAllowedForUrls`) |
| BarBox's own rules | none loosened | The TV page may today only talk to BarBox; that must be opened |
| Other pages | cannot reach it: it listens to nothing | Any page or program on the computer can knock; it must check origin, host and a secret, for ever |
| Rights | A credential of its own, for this alone | A TV's credential, which today can only show a picture, would come to steer things |
| What it takes in BarBox | A new kind of screen and a new connection | Less: a message on a connection that is there |

Sources: [Chrome on local network access](https://developer.chrome.com/blog/local-network-access),
[the guide](https://developer.chrome.com/docs/modern-web-guidance/guides/security/local-network-access),
[WebSockets from 147](https://groups.google.com/a/chromium.org/g/blink-dev/c/O6GMKt44Ups).

**(c) Something better?** A page on the bar's own network, opened on the tablet: it meets the same Chrome rules, needs a
certificate, and opens a door in the bar's network. No. HDMI-CEC does remove the network for one TV, but still has to be told.

**Choose (a).** The program dials out, and BarBox never reaches in.

### What it changes in BarBox

1. **A third kind of screen**, a helper, beside the TV and the bar screen. The same short code, the same approval by a
   manager, a credential of its own that is removed the same way. It says from the start that it is a helper, so it can
   never be approved as anything else by mistake, and it is not counted as a TV.
2. **A connection for it** that the program opens and keeps. Removing the helper ends it at once.
3. **A list of TVs for the bar:** name, brand, which BarBox screen it is, which input is BarBox and which is "the other"
   (football), and whether the owner has allowed it. No addresses and no keys: those stay in the program.
4. **Three commands on the bar screen:** power (which TV, on or off), input (which TV, BarBox or the other) and volume. The
   answer comes back the same way: done, or the TV did not answer.
5. **Buttons beside each TV** where the bar screen lists them, also when there is only one.

### What it takes to be safe

- **Only the bar's staff.** The commands are taken only from the bar screen's connection: a signed-in member of staff or
  the approved bar tablet. A TV's credential cannot send them, nor a guest's phone.
- **Only TVs the owner has approved, twice.** The owner ticks the TV in BarBox, and the TV itself asks whoever stands in
  front of it. The program obeys only for TVs in its own list.
- **Only these verbs.** The cloud can say "TV 2, BarBox". It cannot send an address, a key press or a raw command, so
  somebody who took over an account could turn TVs off, and nothing more.
- **Nothing opened.** The program listens on no port, so there is no firewall rule and no router setting. It talks only to private
  addresses on its own network, follows no redirects, and looks for TVs only when the owner has pressed "Find TVs".
- **Keys stay home,** in the user's own folder, readable by that user only. The TVs' certificates are home-made, so the one
  seen at pairing is remembered, and another is refused.
- **No storms.** One command at a time for each TV, a few a minute, and one that is older than 10 seconds is dropped: a TV must not
  turn on at night because the internet came back.
- **A line in the log** for each: when, which TV, which screen asked.
- **No automatic updates at first.** The set-up line fetches the newest, checks its checksum, and is run again to update.

## Order of work

1. LG and Google TV from the command line (`barbox-tv find`, `pair`, `on`, `input`), tried on real sets.
2. The connection to BarBox behind a switch, at one test bar.
3. The buttons on the bar screen.
4. Samsung with what turns out to work, CEC on the Raspberry Pi, and one HDMI matrix.

Needed first: a yes to download Go, one LG and one Google TV set to try on, and a decision on signing.

## What is built

`cmd/barbox-tv` with LG and Google TV from the command line.

| | |
| --- | --- |
| `internal/tv` | what a TV is to the program: the `Driver` interface that every brand fits behind |
| `internal/lg`, `internal/googletv` | the two brands, each with a stand-in TV in a `...test` folder |
| `internal/lan` | finding (SSDP, mDNS) and Wake on LAN |
| `internal/private` | the only way out: private addresses, no proxy, no redirects, the remembered certificate |
| `internal/store` | the settings file |
| `internal/command` | where orders from BarBox will come in, with the rules above. Nothing is connected to it |
| `internal/cli` | the commands and their texts |

A new brand is a `Driver`, a line in `cmd/barbox-tv` and one for how it is found. A matrix answers `ErrNotSupported` to
everything but inputs.

**Decided while building**

- **LG is asked without a signature.** aiowebostv and lgtv2 send a manifest signed with LG's test key, which shows up as "LG
  Remote App". We send our own short list of permissions, unsigned, as LG's Connect SDK does. **(check)** that the TV then
  gives its power state and MAC address. If it does not tell the state, the app in front decides; if it does not tell the
  MAC address, `--mac` does.
- **LG's certificate may not be its own.** Connect SDK compares with one fixed key, so several sets may show the same. The
  TV's `deviceUUID` is therefore compared too, before our key is sent.
- **Port 3000, without encryption,** is used only when port 3001 is closed at pairing, and never for a set that was paired with
  encryption.
- **LG's off order is sent only to a TV that is on,** and "off" is said when the TV has gone or says so itself.
- **Google TV has two ports.** The code proves the certificate on the pairing port. The one that is remembered is from the
  port for orders, seen right after; **(check)** that they are the same.
- **Google TV's mute key toggles,** so it is only pressed when the TV has told its volume.
- **The settings folder** is the system's own for the user. On Windows the rights come from the folder `%AppData%`.

**Where the facts come from.** The code is our own; none is copied. The facts are from
[aiowebostv](https://github.com/home-assistant-libs/aiowebostv) (Apache-2.0),
[lgtv2](https://github.com/hobbyquaker/lgtv2) (MIT),
[Connect SDK](https://github.com/ConnectSDK/Connect-SDK-Android-Core) (LG; Apache-2.0),
[androidtvremote2](https://github.com/tronikos/androidtvremote2) (Apache-2.0),
[Home Assistant](https://github.com/home-assistant/core) (Apache-2.0),
[Android's key codes](https://developer.android.com/reference/android/view/KeyEvent), and for mDNS
[RFC 6762](https://www.rfc-editor.org/rfc/rfc6762). Thank you to those who worked it out.
