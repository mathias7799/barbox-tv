// A stand-in for tv.barbox.dk: it remembers a TV by its cookie, as BarBox does, and writes down what the page says of
// itself, one line of JSON each time.   node page-server.mjs <port> <log file>
import { appendFileSync } from 'node:fs'
import { createServer } from 'node:http'

const [port, log] = [Number(process.argv[2]), process.argv[3]]
const write = (line) => appendFileSync(log, `${JSON.stringify({ at: Date.now(), ...line })}\n`)
let given = 0

const PAGE = `<!doctype html><meta charset="utf-8"><title>TV</title><body style="background:#123"><script>
  const sound = new AudioContext()
  const say = () => fetch('/said', { method: 'POST', body: JSON.stringify({
    place: [screenLeft, screenTop, innerWidth, innerHeight], screen: [screen.width, screen.height],
    fullScreen: matchMedia('(display-mode: fullscreen)').matches || (innerWidth === screen.width && innerHeight === screen.height),
    sound: sound.state }) })
  setTimeout(say, 1500); setInterval(say, 3000)
</script>`

createServer((request, response) => {
  const tv = /tv=(\w+)/.exec(request.headers.cookie ?? '')?.[1] ?? null
  if (request.url === '/') {
    const code = tv ?? `code${String(++given)}`
    write({ opened: code, remembered: tv !== null })
    response.writeHead(200, { 'content-type': 'text/html', 'set-cookie': `tv=${code}; Max-Age=8640000; HttpOnly; SameSite=Strict` })
    return response.end(PAGE)
  }
  let body = ''
  request.on('data', (part) => (body += part)).on('end', () => {
    if (request.url === '/said') write({ tv, ...JSON.parse(body) })
    response.writeHead(204).end()
  })
}).listen(port, '127.0.0.1')
