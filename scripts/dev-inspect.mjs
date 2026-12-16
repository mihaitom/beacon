// Looks into a running `pnpm dev` session: the Electron window there listens
// for the Chrome DevTools Protocol on localhost:9222 (package.json's
// dev:electron), and this attaches to it without disturbing it - whatever
// was playing, cast or open stays as it was.
//
//   node scripts/dev-inspect.mjs eval "return beacon.store('playback').isPlaying"
//   node scripts/dev-inspect.mjs eval -f probe.js
//   node scripts/dev-inspect.mjs requests fanart 20 "document.querySelector('.mdi-wallpaper').closest('button').click()"
//   node scripts/dev-inspect.mjs console 30 warn
//   node scripts/dev-inspect.mjs profile 5 "await beacon.router.push('/stats')"
//   node scripts/dev-inspect.mjs memory
//   node scripts/dev-inspect.mjs screenshot shot.png ".settings-section" "await beacon.router.push('/settings/services')"
//
// eval runs its code as the body of an async function in the window, with
// `beacon` bound to the app's dev handle (src/renderer/src/devHandle.ts), and
// prints what it returns as JSON. requests records every request whose URL
// contains the pattern for the given seconds - priority, when it was sent,
// when its headers came and when it finished, the numbers that showed a
// stalled image was the browser's doing, not the server's - optionally
// running some code first to trigger them. console prints the window's
// console messages for the given seconds, optionally only those containing
// a filter. profile samples the CPU for the given seconds, again optionally
// after running some code, and lists the functions that took the most time
// themselves, then the app's own functions with everything they call - the
// way to find which of them sets the framework's time off. memory collects
// the garbage first and then reports the JavaScript heap, so that two
// readings compare what is kept rather than what was not swept yet.
// screenshot saves the window as a PNG, or the area from the first to the
// last element a selector matches, optionally after running some code; it
// waits a moment for that code's rendering.
//
// BEACON_DEBUG_PORT points it elsewhere than 9222.
import { readFileSync } from 'node:fs'
import { chromium } from 'playwright'

const port = process.env.BEACON_DEBUG_PORT ?? '9222'
const [command, ...args] = process.argv.slice(2)

const usage = `usage:
  dev-inspect.mjs eval <code> | eval -f <file>
  dev-inspect.mjs requests <url-pattern> [seconds=15] [code to run first]
  dev-inspect.mjs console [seconds=15] [filter]
  dev-inspect.mjs profile [seconds=5] [code to run first]
  dev-inspect.mjs memory
  dev-inspect.mjs screenshot <file.png> [selector] [code to run first]`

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

/** Where a function is, short: the app's own files from src/, a
 * dependency by its name. */
function shortLocation({ url, lineNumber }) {
  if (!url) return ''
  const own = url.match(/\/src\/(.*?)(\?|$)/)
  const dep = url.match(/node_modules\/(?:\.vite\/deps\/)?([^/?]+)/)
  const where = own ? own[1] : dep ? dep[1] : url.replace(/\?.*$/, '')
  return `${where}:${lineNumber + 1}`
}

async function runProfile(page) {
  const [seconds = '5', ...trigger] = args
  const cdp = await page.context().newCDPSession(page)
  await cdp.send('Profiler.enable')
  await cdp.send('Profiler.setSamplingInterval', { interval: 200 })
  await cdp.send('Profiler.start')
  if (trigger.length) await page.evaluate(inWindow(trigger.join(' ')))
  await new Promise((resolve) => setTimeout(resolve, Number(seconds) * 1000))
  const { profile } = await cdp.send('Profiler.stop')
  const byId = new Map(profile.nodes.map((node) => [node.id, node]))
  const parentOf = new Map()
  for (const node of profile.nodes)
    for (const child of node.children ?? []) parentOf.set(child, node.id)
  const label = ({ functionName, ...frame }) =>
    `${functionName || '(anonymous)'}  ${shortLocation(frame)}`
  const selfTime = new Map()
  // With what it calls, for the app's own code only: which of its functions
  // set the framework's time off.
  const ownTime = new Map()
  profile.samples.forEach((id, i) => {
    const us = profile.timeDeltas[i] ?? 0
    const key = label(byId.get(id).callFrame)
    selfTime.set(key, (selfTime.get(key) ?? 0) + us)
    const counted = new Set()
    for (let at = id; at !== undefined; at = parentOf.get(at)) {
      const frame = byId.get(at).callFrame
      if (!/\/src\//.test(frame.url) || /node_modules/.test(frame.url)) continue
      const own = label(frame)
      if (counted.has(own)) continue
      counted.add(own)
      ownTime.set(own, (ownTime.get(own) ?? 0) + us)
    }
  })
  const busy = [...selfTime].filter(([key]) => !key.startsWith('(idle)'))
  const total = busy.reduce((sum, [, us]) => sum + us, 0)
  const top = (entries, n) =>
    entries
      .sort((a, b) => b[1] - a[1])
      .slice(0, n)
      .map(([key, us]) => `${String(Math.round(us / 1000)).padStart(7)} ms  ${key}`)
      .join('\n')
  console.log(`busy ${Math.round(total / 1000)} ms of ${seconds} s, by own time:`)
  console.log(top(busy, 20))
  console.log(`\nthe app's own functions, with what they call:`)
  console.log(top([...ownTime], 20))
}

async function runMemory(page) {
  const cdp = await page.context().newCDPSession(page)
  await cdp.send('HeapProfiler.collectGarbage')
  const heap = await cdp.send('Runtime.getHeapUsage')
  const mb = (bytes) => `${Math.round(bytes / 1048576)} MB`
  console.log(`JavaScript heap: ${mb(heap.usedSize)} used of ${mb(heap.totalSize)}`)
  if (heap.embedderHeapUsedSize !== undefined) {
    console.log(`held by the page beside it: ${mb(heap.embedderHeapUsedSize)}`)
  }
}

async function runScreenshot(page) {
  const [file, selector, ...trigger] = args
  if (!file) throw new Error(usage)
  if (trigger.length) await page.evaluate(inWindow(trigger.join(' ')))
  await page.waitForTimeout(600)
  if (!selector) {
    await page.screenshot({ path: file })
    console.log(file)
    return
  }
  // The union of every match, so a whole tab of sections fits one picture.
  const clip = await page.evaluate((selector) => {
    const boxes = [...document.querySelectorAll(selector)]
      .map((element) => element.getBoundingClientRect())
      .filter((box) => box.width && box.height)
    if (!boxes.length) return null
    const top = Math.min(...boxes.map((box) => box.top))
    const left = Math.min(...boxes.map((box) => box.left))
    const right = Math.max(...boxes.map((box) => box.right))
    const bottom = Math.max(...boxes.map((box) => box.bottom))
    return { x: left, y: top + window.scrollY, width: right - left, height: bottom - top }
  }, selector)
  if (!clip) throw new Error(`nothing visible matches ${selector}`)
  await page.screenshot({ path: file, clip, fullPage: true })
  console.log(file)
}

const commands = {
  eval: runEval,
  screenshot: runScreenshot,
  requests: runRequests,
  console: runConsole,
  profile: runProfile,
  memory: runMemory,
}

try {
  if (!commands[command]) throw new Error(usage)
  await commands[command](await attach())
  process.exit(0)
} catch (error) {
  console.error(error.message)
  process.exit(1)
}
