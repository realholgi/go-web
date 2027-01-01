import assert from 'node:assert/strict';
import { execFileSync, spawn } from 'node:child_process';
import { mkdtemp, readFile, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { createInterface } from 'node:readline';
import { setTimeout as sleep } from 'node:timers/promises';
import { fileURLToPath } from 'node:url';

const chrome = process.env.CHROME || 'chromium';
const repo = fileURLToPath(new URL('../../', import.meta.url));
const tmp = await mkdtemp(join(tmpdir(), 'go-web-browser-'));
let fixture, browser, ws;
try {
  console.log(execFileSync(chrome, ['--version'], { encoding: 'utf8' }).trim());
  const binary = join(tmp, 'fixture');
  execFileSync('go', ['build', '-o', binary, './testdata/browser'], { cwd: repo, stdio: 'inherit' });
  fixture = spawn(binary, [join(repo, 'example')], { stdio: ['pipe', 'pipe', 'inherit'] });
  const lines = createInterface({ input: fixture.stdout });
  const { value: endpoints } = await lines[Symbol.asyncIterator]().next();
  const [http, https, pin] = endpoints.split(' ');
  const profile = join(tmp, 'chrome-profile');
  browser = spawn(chrome, ['--headless', '--remote-debugging-port=0', '--no-first-run',
    `--user-data-dir=${profile}`, `--ignore-certificate-errors-spki-list=${pin}`, 'about:blank'], { stdio: 'ignore' });
  const port = await until(async () => {
    try { return (await readFile(join(profile, 'DevToolsActivePort'), 'utf8')).split('\n')[0]; }
    catch (e) { if (e.code !== 'ENOENT') throw e; }
  }, 'DevTools port');
  const targets = await (await fetch(`http://127.0.0.1:${port}/json/list`)).json();
  ws = new WebSocket(targets.find(t => t.type === 'page').webSocketDebuggerUrl);
  await new Promise((resolve, reject) => {
    ws.addEventListener('open', resolve, { once: true });
    ws.addEventListener('error', reject, { once: true });
  });
  await check(http, https);
  console.log('Checked HTTP and HTTPS proxy scenarios');
} finally {
  ws?.close();
  await Promise.all([stop(browser), stop(fixture)]);
  await rm(tmp, { recursive: true, force: true, maxRetries: 5 });
}

async function stop(process) {
  if (!process || process.exitCode !== null || process.signalCode !== null) return;
  const exited = new Promise(resolve => process.once('exit', resolve));
  process.kill();
  await exited;
}

async function until(test, description) {
  for (let i = 0; i < 100; i++) {
    const result = await test();
    if (result) return result;
    await sleep(50);
  }
  assert.fail(`Timed out: ${description}`);
}

async function check(http, https) {
  let id = 0;
  const errors = [], security = [], requests = new Map();
  ws.addEventListener('message', ({ data }) => {
    const event = JSON.parse(data);
    if (event.method === 'Runtime.exceptionThrown') errors.push(event.params.exceptionDetails.exception?.description);
    if (event.method === 'Log.entryAdded' && event.params.entry.source === 'security' && event.params.entry.level === 'error') {
      security.push(event.params.entry.text);
    }
    if (event.method === 'Network.responseReceived') requests.set(event.params.response.url, event.params.response.status);
  });
  function call(method, params = {}) {
    const message = { id: ++id, method, params };
    return new Promise((resolve, reject) => {
      function response({ data }) {
        const reply = JSON.parse(data);
        if (reply.id !== message.id) return;
        ws.removeEventListener('message', response);
        if (reply.error) reject(new Error(`${method}: ${reply.error.message}`));
        else resolve(reply.result);
      }
      ws.addEventListener('message', response);
      ws.send(JSON.stringify(message));
    });
  }
  async function js(expression) {
    const { result, exceptionDetails } = await call('Runtime.evaluate', { expression, awaitPromise: true, returnByValue: true });
    assert.ok(!exceptionDetails, exceptionDetails?.exception?.description);
    return result.value;
  }
  async function navigate(url) {
    const { errorText } = await call('Page.navigate', { url });
    assert.equal(errorText, undefined);
    await until(() => js(`location.href === ${JSON.stringify(url)} && document.readyState === 'complete'`), url);
  }
  const node = selector => `document.querySelector(${JSON.stringify(selector)})`;
  async function manifest(path, origin) {
    const result = await call('Page.getAppManifest');
    const manifestURL = `${origin}${path}manifest.webmanifest`;
    assert.equal(result.url, manifestURL);
    assert.deepEqual(result.errors, []);
    assert.equal(requests.get(manifestURL), 200);
    const data = JSON.parse(result.data);
    for (const field of ['id', 'scope', 'start_url']) assert.equal(data[field], path);
    assert.equal(data.display, 'standalone');
    assert.equal(await js('window.isSecureContext'), true);
    const icons = data.icons.map(icon => [icon.src, +icon.sizes.split('x')[0]]);
    assert.deepEqual(icons, [
      [`${path}static/icon-192.png`, 192], [`${path}static/icon-512.png`, 512], [`${path}static/icon-maskable-512.png`, 512],
    ]);
    assert.equal(data.icons[2].purpose, 'maskable');
    const apple = await js(`${node('link[rel=apple-touch-icon]')}.getAttribute('href')`);
    assert.equal(apple, `${path}static/apple-touch-icon.png`);
    for (const [url, size] of [...icons, [apple, 180]]) {
      assert.deepEqual(await js(`(async () => { const image = new Image(); image.src = ${JSON.stringify(url)}; await image.decode(); return [image.naturalWidth, image.naturalHeight]; })()`), [size, size]);
    }
    assert.equal(requests.get(new URL(`${path}static/logo.png`, origin).href), 200);
    assert.equal(requests.get(new URL(`${path}static/shared/bootstrap/bootstrap.bundle.min.js`, origin).href), 200);
  }

  await Promise.all(['Page', 'Runtime', 'Log', 'Network'].map(domain => call(`${domain}.enable`)));
  for (const origin of [http, https]) {
    for (const path of ['/', '/two/', '/plain/']) {
      await navigate(origin + path);
      if (path === '/plain/') {
        assert.equal(await js(node('link[rel=manifest]') + ' === null'), true);
        assert.equal(await js(`fetch('${path}manifest.webmanifest').then(r => r.status)`), 404);
      } else {
        await manifest(path, origin);
      }
    }
  }
  for (const [path, link, active, current] of [
    ['/two/%69tems', '#items-nav', true, 'page'],
    ['/two/%69tems/detail', '#items-nav', true, null],
    ['/two/bytes/%ff%78%2fleaf', '#bytes-nav', true, 'page'],
    ['/two/bytes/%ff%78%2fleaf/detail', '#bytes-nav', true, null],
    ['/two/bytes/%ff%78/leaf', '#bytes-nav', false, null],
    ['/two/bytes/%fe%78%2fleaf', '#bytes-nav', false, null],
  ]) {
    await navigate(https + path);
    const csp = await js(`fetch(location.href).then(r => r.headers.get('Content-Security-Policy'))`);
    assert.match(csp, /(?:^|; )script-src 'self' 'sha256-[^']+'/);
    assert.ok(!csp.includes("'unsafe-inline'"));
    assert.equal(await js(`${node(link)}.classList.contains('active')`), active, path);
    assert.equal(await js(`${node(link)}.getAttribute('aria-current')`), current, path);
  }
  assert.deepEqual(security, []);
  assert.deepEqual(errors, []);
}
