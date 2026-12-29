// linux.sh with a real browser and a stand-in for tv.barbox.dk: two screens, a late network, a close, a crash.
//
//   node tests/linux-browser.test.mjs [name=path ...]     e.g. google-chrome=/usr/bin/google-chrome
//
// The browser runs headless with two made-up screens, in a home folder of its own, so it touches nothing of the
// person's: no window, no profile, no desktop. What this cannot show is how a real desktop places windows.
import { spawn, spawnSync } from 'node:child_process'
import { chmodSync, existsSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, rmSync, symlinkSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'

const here = dirname(fileURLToPath(import.meta.url))
const wanted = process.argv.slice(2)
const browsers = wanted.length > 0 ? wanted.map((entry) => entry.split('=')) : [['google-chrome', '/usr/bin/google-chrome'], ['microsoft-edge', '/usr/bin/microsoft-edge']]
const wait = (seconds) => new Promise((done) => setTimeout(done, seconds * 1000))
let failed = 0
const ok = (what, good, seen = '') => {
  console.log(`${good ? '  ok    ' : '  FAILED'} ${what}${good ? '' : ` ${JSON.stringify(seen)}`}`)
  if (!good) failed += 1
  return good
}

for (const [index, [name, path]] of browsers.entries()) {
  if (!existsSync(path)) { console.log(`${name}: not on this computer, skipped`); continue }
  console.log(`${name} (${path})`)
  const box = mkdtempSync(join(tmpdir(), 'barbox-tv-'))
  const [home, run, bin, log] = ['home', 'run', 'bin', 'said.log'].map((part) => join(box, part))
  for (const folder of [home, run, bin]) mkdirSync(folder)
  const port = 18470 + index
  // Every program of the computer but its browsers and what speaks to its desktop: only the wrapped one can be found.
  const mine = new Set([name, 'xrandr', 'xset', 'systemd-inhibit', 'gnome-session-inhibit', 'kde-inhibit'])
  for (const file of readdirSync('/usr/bin')) if (!mine.has(file) && !/chrom|edge/i.test(file)) symlinkSync(join('/usr/bin', file), join(bin, file))
  // The player outside its folder, so it can still be asked after it has been removed.
  writeFileSync(join(box, 'player'), readFileSync(join(here, '..', 'linux.sh'), 'utf8').split("<<'BARBOX_TV_PLAYER'\n")[1].split('\nBARBOX_TV_PLAYER\n')[0])
  const program = (file, text) => { writeFileSync(join(bin, file), text); chmodSync(join(bin, file), 0o755) }
  program(name, `#!/bin/sh\nexec "${path}" --headless=new --screen-info='{0,0 1920x1080}{1920,0 1280x720}' ${process.env.NO_SANDBOX ? '--no-sandbox' : ''} "$@"\n`)
  program('xrandr', "#!/bin/sh\nprintf ' 0: +*HDMI-1 1920/530x1080/300+0+0  HDMI-1\\n 1: +HDMI-2 1280/530x720/300+1920+0  HDMI-2\\n'\n")
  // The computer's own are not asked: this is not its owner's evening.
  for (const file of ['systemd-inhibit', 'gnome-session-inhibit', 'xset']) program(file, '#!/bin/sh\nexit 1\n')
  const env = { HOME: home, XDG_RUNTIME_DIR: run, PATH: bin, DISPLAY: ':none', LANG: 'en_GB.UTF-8', XDG_CURRENT_DESKTOP: 'test', BARBOX_TV_ADDRESS: `http://127.0.0.1:${port}/` }
  const script = (...words) => spawnSync('setsid', ['-w', 'sh', ...words], { env, input: '', encoding: 'utf8', timeout: 90_000, stdio: ['pipe', 'pipe', 'pipe'] })
  const lines = () => (existsSync(log) ? readFileSync(log, 'utf8').trim().split('\n').filter(Boolean).map((line) => JSON.parse(line)) : [])
  const until = async (seconds, test) => { for (let n = 0; n < seconds * 2; n += 1) { if (test()) return true; await wait(0.5) } return false }
  const mains = (number) => spawnSync('sh', ['-c', '. "$1"; browser=$2; browsers_of "$(profile "$3")"', 'sh', join(box, 'player'), name, String(number)], { env: { ...env, BARBOX_TV_LIBRARY: '1' }, encoding: 'utf8' }).stdout.trim().split('\n').filter(Boolean).map(Number)
  let server
  try {
    const setup = script(join(here, '..', 'linux.sh'))
    ok('sets up', setup.status === 0 && setup.stderr === '', setup.stderr)
    await wait(8)
    server = spawn(process.execPath, [join(here, 'page-server.mjs'), String(port), log], { stdio: 'inherit' })
    const open = ok('opens by itself when the network comes 8 seconds late', await until(60, () => new Set(lines().filter((line) => line.opened).map((line) => line.opened)).size === 2), lines())
    if (!open) { console.log(readFileSync(join(home, '.local/share/barbox-tv/log'), 'utf8')); continue }
    const codes = [...new Set(lines().filter((line) => line.opened).map((line) => line.opened))]
    await until(20, () => codes.every((code) => lines().some((line) => line.tv === code && line.fullScreen)))
    const said = codes.map((code) => lines().findLast((line) => line.tv === code && line.place))
    ok('fills each screen, one TV on each', said.map((line) => String(line?.place)).sort().join(' ') === '0,0,1920,1080 1920,0,1280,720', said)
    ok('has sound without a click', said.every((line) => line?.sound === 'running'), said)

    const back = async (what, end) => {
      const from = Date.now()
      end()
      const good = await until(25, () => lines().some((line) => line.at > from && line.opened))
      const line = lines().find((entry) => entry.at > from && entry.opened)
      ok(`${what}: back after ${line ? ((line.at - from) / 1000).toFixed(1) : '?'} s, with its code`, good && line.remembered && codes.includes(line.opened), line)
      await wait(4)
    }
    // A browser writes a new cookie down within 30 seconds; one that dies before that may have forgotten it.
    await wait(30)
    await back('closed', () => process.kill(mains(1)[0], 'SIGTERM'))
    await wait(30)
    await back('crashed', () => process.kill(mains(2)[0], 'SIGKILL'))
    await wait(3)
    // As when the power is cut: everything gone at once, and the browser's lock left behind.
    const player = Number(readFileSync(join(run, 'barbox-tv/pid'), 'utf8'))
    await back('after a power cut', () => {
      process.kill(player, 'SIGKILL')
      for (const pid of [...mains(1), ...mains(2)]) process.kill(pid, 'SIGKILL')
      spawn('setsid', ['sh', join(home, '.local/share/barbox-tv/player.sh'), 'start'], { env, stdio: 'ignore', detached: true }).unref()
    })
    script(join(here, '..', 'linux.sh'), '--remove')
    ok('--remove closes it and leaves nothing', mains(1).length + mains(2).length === 0 && !existsSync(join(home, '.local/share/barbox-tv')) && !existsSync(join(home, '.config/autostart/barbox-tv.desktop')))
  } finally {
    if (existsSync(join(home, '.local/share/barbox-tv/player.sh'))) script(join(home, '.local/share/barbox-tv/player.sh'), 'stop')
    server?.kill()
    rmSync(box, { recursive: true, force: true })
  }
}
console.log(failed === 0 ? 'all passed' : `${failed} failed`)
process.exitCode = failed === 0 ? 0 : 1
