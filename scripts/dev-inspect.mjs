// Looks into a running `pnpm dev` session: the Electron window there listens
// for the Chrome DevTools Protocol on localhost:9222 (package.json's
// dev:electron), and this attaches to it without disturbing it - whatever
// was playing, cast or open stays as it was.
//
//   node scripts/dev-inspect.mjs eval "return beacon.store('playback').isPlaying"
//   node scripts/dev-inspect.mjs eval -f probe.js
//   node scripts/dev-inspect.mjs requests fanart 20 "document.querySelector('.mdi-wallpaper').closest('button').click()"
//   node scripts/dev-inspect.mjs console 30 warn
//
// eval runs its code as the body of an async function in the window, with
// `beacon` bound to the app's dev handle (src/renderer/src/devHandle.ts), and
// prints what it returns as JSON. requests records every request whose URL
// contains the pattern for the given seconds - priority, when it was sent,
// when its headers came and when it finished, the numbers that showed a
// stalled image was the browser's doing, not the server's - optionally
// running some code first to trigger them. console prints the window's
// console messages for the given seconds, optionally only those containing
// a filter.
//
// BEACON_DEBUG_PORT points it elsewhere than 9222.
import { readFileSync } from 'node:fs'
import { chromium } from 'playwright'

const port = process.env.BEACON_DEBUG_PORT ?? '9222'
const [command, ...args] = process.argv.slice(2)

const usage = `usage:
  dev-inspect.mjs eval <code> | eval -f <file>
  dev-inspect.mjs requests <url-pattern> [seconds=15] [code to run first]
  dev-inspect.mjs console [seconds=15] [filter]`

async function attach() {
  let browser
  try {
    browser = await chromium.connectOverCDP(`http://localhost:${port}`)
  } catch {
    throw new Error(`nothing listening on localhost:${port} - is \`pnpm dev\` running?`)
  }
  const page = browser
    .contexts()
    .flatMap((context) => context.pages())
    .find((p) => !p.url().startsWith('devtools://'))
  if (!page) throw new Error('no Beacon window found')
  return page
}

const inWindow = (code) => `(async () => { const beacon = window.__beacon; ${code} })()`

async function runEval(page) {
  const code = args[0] === '-f' ? readFileSync(args[1], 'utf8') : args.join(' ')
  if (!code) throw new Error(usage)
  const result = await page.evaluate(inWindow(code))
  console.log(typeof result === 'string' ? result : JSON.stringify(result, null, 2))
}

async function runRequests(page) {
  const [pattern, seconds = '15', ...trigger] = args
  if (!pattern) throw new Error(usage)
  const cdp = await page.context().newCDPSession(page)
  await cdp.send('Network.enable')
  const start = Date.now()
  const since = () => Date.now() - start
  const seen = new Map()
  cdp.on('Network.requestWillBeSent', ({ requestId, request, type }) => {
    if (!request.url.includes(pattern)) return
    seen.set(requestId, {
      url: request.url,
      type,
      priority: request.initialPriority,
      sent: since(),
    })
  })
  cdp.on('Network.responseReceived', ({ requestId, response }) => {
    const entry = seen.get(requestId)
    if (entry) Object.assign(entry, { status: response.status, headers: since() })
  })
  cdp.on('Network.loadingFinished', ({ requestId }) => {
    const entry = seen.get(requestId)
    if (entry) entry.finished = since()
  })
  cdp.on('Network.loadingFailed', ({ requestId, errorText }) => {
    const entry = seen.get(requestId)
    if (entry) Object.assign(entry, { failed: errorText, finished: since() })
  })
  if (trigger.length) await page.evaluate(inWindow(trigger.join(' ')))
  await new Promise((resolve) => setTimeout(resolve, Number(seconds) * 1000))
  for (const entry of seen.values()) {
    const url = entry.url.replace(/([?&](token|t|s|u|p)=)[^&]+/g, '$1…')
    const timing = `sent ${entry.sent} ms, headers ${entry.headers ?? '-'} ms, done ${entry.finished ?? 'open'}`
    const outcome = entry.failed ?? entry.status ?? 'pending'
    console.log(`${entry.type} ${entry.priority} [${outcome}] ${timing}  ${url}`)
  }
  if (!seen.size) console.log(`no request matching "${pattern}" in ${seconds} s`)
}

async function runConsole(page) {
  const [seconds = '15', filter = ''] = args
  page.on('console', (message) => {
    const line = `[${message.type()}] ${message.text()}`
    if (line.includes(filter)) console.log(line)
  })
  await new Promise((resolve) => setTimeout(resolve, Number(seconds) * 1000))
}

const commands = { eval: runEval, requests: runRequests, console: runConsole }

try {
  if (!commands[command]) throw new Error(usage)
  await commands[command](await attach())
  process.exit(0)
} catch (error) {
  console.error(error.message)
  process.exit(1)
}
