import { test, expect } from '@playwright/test';

const username = '<img src=x onerror=alert(1)>';

async function fillConnection(page) {
  await page.getByLabel('Console address').fill('https://console.test');
  await page.getByLabel('Protect username').fill(username);
  await page.getByLabel('Protect password', { exact: true }).fill('browser-only-protect-secret');
}

test('setup page is usable and honest about paging availability', async ({ page }) => {
  await page.goto('/');
  await expect(page).toHaveTitle('talk2horn · Paging console');
  await expect(page.getByRole('heading', { name: 'Connect your space.' })).toBeVisible();
  await expect(page.getByText('Not available yet', { exact: true })).toBeVisible();
  await expect(page.getByRole('link', { name: 'Service health' })).toHaveAttribute('href', '/healthz');
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
});

test('unauthenticated visitors reach a keyboard-accessible sign-in form', async ({ browser, baseURL }) => {
  const context = await browser.newContext({ baseURL, storageState: { cookies: [], origins: [] } });
  try {
    const page = await context.newPage();
    await page.goto('/');
    await expect(page).toHaveURL(/\/login$/);
    await page.getByLabel('Username', { exact: true }).focus();
    await page.keyboard.press('Tab');
    await expect(page.getByLabel('Password', { exact: true })).toBeFocused();
    await page.keyboard.press('Tab');
    await expect(page.getByRole('button', { name: 'Sign in' })).toBeFocused();
  } finally {
    await context.close();
  }
});

test('connection saves through htmx without navigation, secrets, or CDN requests', async ({ page }) => {
  const external = [];
  const errors = [];
  page.on('request', request => {
    if (new URL(request.url()).hostname !== '127.0.0.1') external.push(request.url());
  });
  page.on('pageerror', error => errors.push(error.message));
  await page.goto('/');
  await expect.poll(() => page.evaluate(() => window.htmx?.config.allowEval)).toBe(false);
  const document = await page.evaluateHandle(() => window.document);
  await fillConnection(page);
  await page.getByRole('button', { name: 'Save connection' }).click();
  await expect(page.getByRole('status')).toContainText('Connection saved.');
  expect(await page.evaluate(previous => previous === window.document, document)).toBe(true);
  await expect(page.getByLabel('Protect password', { exact: true })).toHaveValue('');
  expect(await page.content()).not.toContain('browser-only-protect-secret');
  await expect(page.getByLabel('Protect username')).toHaveValue(username);
  await expect(page.locator('img')).toHaveCount(0);
  expect(external).toEqual([]);
  expect(errors).toEqual([]);
});

test('request failures are visible and recoverable', async ({ page }) => {
  await page.goto('/');
  await fillConnection(page);
  await page.route('**/settings/protect', route => route.fulfill({ status: 500, body: 'failure' }));
  await page.getByRole('button', { name: 'Save connection' }).click();
  await expect(page.getByRole('alert')).toContainText('Unable to complete');
  await page.unroute('**/settings/protect');
  await page.getByRole('button', { name: 'Save connection' }).click();
  await expect(page.getByRole('status')).toContainText('Connection saved.');
  await expect(page.getByRole('alert')).toBeHidden();
});

test('console search preserves unsaved fields and selection does not save', async ({ page }) => {
  await page.route('**/protect/find-consoles', async route => {
    expect(route.request().method()).toBe('POST');
    expect(new URLSearchParams(route.request().postData()).get('csrf')).toBeTruthy();
    await route.fulfill({
      contentType: 'text/html',
      body: '<div id="console-search"><a href="/?console=192.168.10.5">Use 192.168.10.5</a></div>',
    });
  });
  await page.goto('/');
  await fillConnection(page);
  await page.getByRole('button', { name: 'Find local consoles' }).click();
  await expect(page.getByRole('link', { name: 'Use 192.168.10.5' })).toBeVisible();
  await expect(page.getByLabel('Protect username')).toHaveValue(username);
  await expect(page.getByLabel('Protect password', { exact: true })).toHaveValue('browser-only-protect-secret');
  await page.getByRole('link', { name: 'Use 192.168.10.5' }).click();
  await expect(page.getByLabel('Console address')).toHaveValue('https://192.168.10.5');
  await expect(page.getByRole('status')).toContainText('not saved or contacted');
  await page.goto('/');
  await expect(page.getByLabel('Console address')).not.toHaveValue('https://192.168.10.5');
});

test('Protect sign-in prompts in a keyboard-accessible MFA dialog and clears submitted codes', async ({ page }) => {
  await page.goto('/');
  const csrf = await page.locator('input[name="csrf"]').first().inputValue();
  const generation = await page.locator('input[name="connection_generation"]').first().inputValue();
  const fragment = message => `
    <form action="/protect/sign-in" method="post" hx-post="/protect/sign-in" hx-target="#workspace">
      <input type="hidden" name="csrf" value="${csrf}">
      <input type="hidden" name="connection_generation" value="${generation}">
      <button type="submit">Enter authenticator code</button>
    </form>
    <dialog id="protect-mfa-dialog" class="mfa-dialog" open aria-labelledby="mfa-heading">
      <h2 id="mfa-heading">Verify Protect sign-in</h2>
      <div role="alert">${message}</div><p data-request-error role="alert" hidden></p>
      <form action="/protect/sign-in" method="post" hx-post="/protect/sign-in" hx-target="#workspace">
        <input type="hidden" name="csrf" value="${csrf}">
        <input type="hidden" name="connection_generation" value="${generation}">
        <label for="mfa-code">Authenticator code</label>
        <input id="mfa-code" name="mfa_code" inputmode="numeric" autocomplete="one-time-code" pattern="[0-9]{6}" maxlength="6" required autofocus>
        <button type="submit">Verify and sign in</button>
      </form>
      <form method="dialog"><button type="submit">Cancel</button></form>
    </dialog><p id="request-error" role="alert" hidden></p>`;
  let discoveries = 0;
  await page.route('**/protect/discover', async route => {
    discoveries++;
    await route.abort();
  });
  await page.route('**/settings/protect', async route => {
    const form = new URLSearchParams(route.request().postData());
    expect(form.get('sign_in')).toBe('true');
    expect(form.get('csrf')).toBe(csrf);
    await route.fulfill({ status: 422, contentType: 'text/html', body: fragment('Enter a current code.') });
  });
  let requests = 0;
  await page.route('**/protect/sign-in', async route => {
    const form = new URLSearchParams(route.request().postData());
    expect(form.get('csrf')).toBe(csrf);
    expect(form.get('connection_generation')).toBe(generation);
    if (!form.has('mfa_code')) {
      await route.fulfill({ status: 422, contentType: 'text/html', body: fragment('Enter a current code.') });
      return;
    }
    expect(form.get('mfa_code')).toBe('654321');
    requests++;
    if (requests === 2) {
      await route.abort('failed');
      return;
    }
    await route.fulfill({
      status: requests === 1 ? 429 : 200,
      contentType: 'text/html',
      body: requests === 1 ? fragment('Too many verification attempts.') : '<p role="status">Signed in to Protect.</p>',
    });
  });
  await fillConnection(page);
  await page.getByRole('button', { name: 'Save and sign in' }).click();
  const dialog = page.getByRole('dialog', { name: 'Verify Protect sign-in' });
  await expect(dialog).toBeVisible();
  await expect(page.locator('#protect-mfa-dialog:modal')).toBeVisible();
  await expect(page.getByLabel('Authenticator code')).toBeFocused();
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
  await page.keyboard.press('Tab');
  await expect(dialog.getByRole('button', { name: 'Verify and sign in' })).toBeFocused();
  await page.keyboard.press('Tab');
  await expect(dialog.getByRole('button', { name: 'Cancel' })).toBeFocused();
  await page.getByLabel('Authenticator code').fill('654321');
  await page.keyboard.press('Escape');
  await expect(dialog).toBeHidden();
  await expect(page.getByLabel('Authenticator code')).toHaveValue('');
  await page.getByRole('button', { name: 'Enter authenticator code' }).click();
  await expect(dialog).toBeVisible();
  await page.getByLabel('Authenticator code').fill('654321');
  await dialog.getByRole('button', { name: 'Verify and sign in' }).click();
  await expect(dialog.getByRole('alert')).toContainText('Too many verification attempts.');
  await expect(page.getByLabel('Authenticator code')).toHaveValue('');
  expect(await page.content()).not.toContain('654321');
  const failed = page.waitForEvent('requestfailed', request => request.url().endsWith('/protect/sign-in'));
  await page.getByLabel('Authenticator code').fill('654321');
  await dialog.getByRole('button', { name: 'Verify and sign in' }).click();
  await failed;
  await expect(dialog.locator('[data-request-error]')).toContainText('Unable to complete');
  await expect(page.getByLabel('Authenticator code')).toHaveValue('');
  expect(await page.content()).not.toContain('654321');
  await page.getByLabel('Authenticator code').fill('654321');
  await dialog.getByRole('button', { name: 'Verify and sign in' }).click();
  await expect(dialog).toHaveCount(0);
  await expect(page.getByRole('status')).toContainText('Signed in to Protect');
  expect(discoveries).toBe(0);
});

test('inventory filter is server-driven and survives workspace updates', async ({ page }) => {
  await page.goto('/');
  const filter = page.getByRole('checkbox', { name: 'Show all devices' });
  await filter.check();
  await page.getByRole('button', { name: 'Apply filter' }).click();
  await expect(filter).toBeChecked();
  await expect(page.locator('form[action="/settings/protect"] input[name="devices"]')).toHaveValue('all');
  await filter.uncheck();
  await page.getByRole('button', { name: 'Apply filter' }).click();
  await expect(filter).not.toBeChecked();
  await expect(page.locator('form[action="/settings/protect"] input[name="devices"]')).toHaveCount(0);
});

test('sanitized diagnostics copy handles clipboard and request failures', async ({ page, baseURL }) => {
  await page.addInitScript(() => {
    const fetch = window.fetch.bind(window);
    let requestPending = false;
    window.fetch = (...args) => {
      requestPending = true;
      return fetch(...args).finally(() => { requestPending = false; });
    };
    Object.defineProperty(navigator, 'clipboard', {
      configurable: true,
      value: {
        write: async items => {
          if (!requestPending) throw new Error('Clipboard write must precede the fetch response');
          const data = await items[0].getType('text/plain');
          window.copiedDiagnostics = await data.text();
        },
      },
    });
  });
  await page.route(new URL('/', baseURL).href, route => route.fulfill({
    contentType: 'text/html',
    body: `<!doctype html><html><head><script src="/static/app.js" defer></script></head><body>
      <button data-copy-diagnostics="/protect/diagnostics">Copy sanitized diagnostics</button>
      <a href="/protect/diagnostics" download="talk2horn-diagnostics.json">Download diagnostics</a>
      <p data-diagnostics-status role="status" hidden></p></body></html>`,
  }));
  const report = { report_version: 1, console: { protect_version: '7.4.114' }, devices: [] };
  let requests = 0;
  await page.route('**/protect/diagnostics', route => route.fulfill({
    status: ++requests === 2 ? 503 : 200,
    contentType: 'application/json',
    body: JSON.stringify(report),
  }));
  await page.goto('/');
  await page.getByRole('button', { name: 'Copy sanitized diagnostics' }).click();
  await expect(page.getByRole('status')).toContainText('diagnostics copied');
  expect(JSON.parse(await page.evaluate(() => window.copiedDiagnostics))).toEqual(report);
  await page.getByRole('button', { name: 'Copy sanitized diagnostics' }).click();
  await expect(page.getByRole('alert')).toContainText('Use Download diagnostics');
  await page.evaluate(() => Object.defineProperty(navigator, 'clipboard', { value: undefined }));
  await page.getByRole('button', { name: 'Copy sanitized diagnostics' }).click();
  await expect(page.getByRole('alert')).toContainText('clipboard access may require HTTPS');
  expect(requests).toBe(2);
  await expect(page.getByRole('link', { name: 'Download diagnostics' })).toHaveAttribute('href', '/protect/diagnostics');
});

test('audio-format diagnostic is explicit, silent and recoverable', async ({ page }) => {
  await page.goto('/');
  await page.evaluate(() => { window.htmx.config.defaultSettleDelay = 200; });
  const csrf = await page.locator('input[name="csrf"]').first().inputValue();
  const generation = await page.locator('input[name="connection_generation"]').first().inputValue();
  const fragment = (status, message) => `<p role="${status === 200 ? 'status' : 'alert'}">${message}</p>
    <form action="/protect/audio-descriptor" method="post" hx-post="/protect/audio-descriptor" hx-target="#workspace" hx-swap="innerHTML" hx-disabled-elt="find button">
      <input type="hidden" name="csrf" value="${csrf}">
      <input type="hidden" name="connection_generation" value="${generation}">
      <input type="hidden" name="device_id" value="fixture-horn">
      <button type="submit">Check audio format (no sound)</button>
    </form>${status ? `<div data-audio-descriptor role="status">Talkback descriptor HTTP status: ${status}.
      ${status === 200 ? 'Codec: aac. Sample rate: 32000. Bits per sample: Not reported. Single-tone test uses 24 kHz Opus over WebRTC.' : 'No verified audio-format descriptor.'}</div>` : ''}`;
  await page.route('**/settings/protect', route => route.fulfill({
    contentType: 'text/html', body: fragment(0, 'No stream will be opened.'),
  }));
  let requests = 0;
  let audioRequests = 0;
  await page.route('**/protect/{test-tone,tone-status,stop-tone}', route => {
    audioRequests++;
    return route.fulfill({ status: 500 });
  });
  let release;
  const pending = new Promise(resolve => { release = resolve; });
  await page.route('**/protect/audio-descriptor', async route => {
    const form = new URLSearchParams(route.request().postData());
    expect(route.request().method()).toBe('POST');
    expect(form.get('csrf')).toBe(csrf);
    expect(form.get('connection_generation')).toBe(generation);
    expect(form.get('device_id')).toBe('fixture-horn');
    expect(form.has('confirm_audio')).toBe(false);
    requests++;
    if (requests === 1) {
      await pending;
      return route.fulfill({ status: 502, contentType: 'text/html', body: fragment(404, 'Audio-format diagnostic failed. Endpoint unavailable.') });
    }
    return route.fulfill({ contentType: 'text/html', body: fragment(200, 'Audio-format descriptor read. No stream opened.') });
  });
  await fillConnection(page);
  await page.getByRole('button', { name: 'Save connection', exact: true }).click();
  const check = page.getByRole('button', { name: 'Check audio format (no sound)' });
  await expect(check).toBeVisible();
  await expect(page.locator('#workspace')).not.toHaveClass(/\bhtmx-settling\b/);
  expect(requests).toBe(0);
  await check.focus();
  await page.keyboard.press('Enter');
  await expect(check).toBeDisabled();
  release();
  await expect(page.getByRole('alert')).toContainText('Audio-format diagnostic failed');
  await expect(page.locator('[data-audio-descriptor]')).toContainText('HTTP status: 404');
  await expect(check).toBeEnabled();
  await expect(page.locator('#workspace')).not.toHaveClass(/\bhtmx-settling\b/);
  await check.click();
  await expect(page.locator('[data-audio-descriptor]')).toContainText('Sample rate: 32000');
  await expect(page.locator('[data-audio-descriptor]')).toContainText('Not reported');
  expect(requests).toBe(2);
  expect(audioRequests).toBe(0);
});

test('tone test requires confirmation and exposes recoverable failures and stop', async ({ page }) => {
  await page.addInitScript(() => {
    window.__monitorAudio = { gain: null, starts: 0 };
    class TestAudio {
      constructor() { this.currentTime = 0; this.state = 'running'; this.destination = {}; }
      resume() { return Promise.resolve(); }
      createGain() {
        const gain = { gain: { value: 0 }, connect() {} };
        window.__monitorAudio.gain = gain;
        return gain;
      }
      createBuffer() { return { duration: 0.02, getChannelData: () => new Float32Array(480) }; }
      createBufferSource() { return { connect() {}, disconnect() {}, start() { window.__monitorAudio.starts++; } }; }
    }
    window.AudioContext = TestAudio;
  });
  await page.routeWebSocket('**/protect/tone-monitor', socket => {
    socket.onMessage(message => {
      expect(JSON.parse(message).device_id).toBe('fixture-horn');
      socket.send(JSON.stringify({ type: 'ready' }));
      socket.send(Buffer.alloc(960));
    });
  });
  await page.goto('/');
  const csrf = await page.locator('input[name="csrf"]').first().inputValue();
  const generation = await page.locator('input[name="connection_generation"]').first().inputValue();
  const fragment = message => `<p role="alert">${message}</p><article class="device">
    <form action="/protect/test-tone" method="post" hx-post="/protect/test-tone" hx-target="#workspace" hx-disabled-elt="find button" data-tone-form>
      <input type="hidden" name="csrf" value="${csrf}">
      <input type="hidden" name="connection_generation" value="${generation}">
      <input type="hidden" name="device_id" value="fixture-horn">
      <label>Tone level (% digital peak)<input type="number" name="tone_level" min="0" max="100" value="1" required></label>
      <label>Tone duration (seconds)<input type="number" name="tone_duration" min="1" max="30" value="1" required></label>
      <label><input type="checkbox" name="confirm_audio" value="yes" required>I understand this will play sound.</label>
      <label><input type="checkbox" name="confirm_opus" value="yes" required>I understand the Opus format may remain selected.</label>
      <button type="submit">Play test tone</button>
    </form>
    <div data-tone-progress hidden>
      <p data-tone-phase role="status">Waiting for the test to start.</p>
      <progress aria-label="Audio frames sent" max="1" value="0"></progress>
      <p data-tone-count></p>
    </div>
    <div data-tone-listener>
      <button type="button" data-tone-listen aria-pressed="false">Unmute computer monitor</button>
      <p data-tone-listen-status role="status">Computer monitor muted.</p>
    </div>
    <form action="/protect/stop-tone" method="post" hx-post="/protect/stop-tone" hx-target="#workspace">
      <input type="hidden" name="csrf" value="${csrf}">
      <input type="hidden" name="connection_generation" value="${generation}">
      <input type="hidden" name="device_id" value="fixture-horn">
      <button type="submit">Stop test tone</button>
    </form></article>`;
  await page.route('**/settings/protect', route => route.fulfill({
    contentType: 'text/html', body: fragment('Check the horn volume first.'),
  }));
  let requests = 0;
  let progressRequests = 0;
  let progress = { phase: 'transport_ready', codec: 'opus', device_id: 'fixture-horn', frames_sent: 0, total_frames: 660, duration: 12, level: 25 };
  await page.route('**/protect/tone-status', route => {
    progressRequests++;
    if (progress === null) return route.fulfill({ status: 503 });
    return route.fulfill({ json: progress });
  });
  let release;
  const pending = new Promise(resolve => { release = resolve; });
  await page.route('**/protect/test-tone', async route => {
    const form = new URLSearchParams(route.request().postData());
    expect(form.get('csrf')).toBe(csrf);
    expect(form.get('connection_generation')).toBe(generation);
    expect(form.get('device_id')).toBe('fixture-horn');
    expect(form.get('confirm_audio')).toBe('yes');
    expect(form.get('tone_level')).toBe('25');
    expect(form.get('tone_duration')).toBe('12');
    expect(form.get('confirm_opus')).toBe('yes');
    requests++;
    await pending;
    await route.fulfill({ status: 502, contentType: 'text/html', body: fragment('Audio test failed. Fixture transport unavailable.') });
  });
  await page.route('**/protect/stop-tone', route => route.fulfill({
    contentType: 'text/html', body: '<p role="status">No audio test is running on this horn.</p>',
  }));
  await fillConnection(page);
  await page.getByRole('button', { name: 'Save connection', exact: true }).click();
  await page.getByRole('button', { name: 'Unmute computer monitor' }).click();
  await expect(page.locator('[data-tone-listen-status]')).toHaveText('Computer monitor ready.');
  await expect.poll(() => page.evaluate(() => window.__monitorAudio.starts)).toBe(1);
  expect(await page.evaluate(() => window.__monitorAudio.gain.gain.value)).toBe(1);
  await page.getByRole('button', { name: 'Mute computer monitor' }).click();
  expect(await page.evaluate(() => window.__monitorAudio.gain.gain.value)).toBe(0);
  await page.getByRole('button', { name: 'Unmute computer monitor' }).click();
  const play = page.getByRole('button', { name: 'Play test tone' });
  await play.click();
  expect(requests).toBe(0);
  expect(progressRequests).toBe(0);
  await page.getByLabel('Tone level (% digital peak)').fill('25');
  await page.getByLabel('Tone duration (seconds)').fill('12');
  await page.getByRole('checkbox', { name: 'I understand this will play sound.' }).check();
  await play.click();
  expect(requests).toBe(0);
  await page.getByRole('checkbox', { name: 'I understand the Opus format may remain selected.' }).check();
  await play.click();
  await expect(play).toBeDisabled();
  await expect(page.locator('[data-tone-phase]')).toHaveText('Audio transport ready; playback is unverified.');
  const compatibilityNotice = 'Protect token endpoint returned HTTP 404; using the signed-in session cookie only for this test.';
  progress = { ...progress, notice: compatibilityNotice };
  await expect(page.locator('[data-tone-phase]')).toHaveText(`Audio transport ready; playback is unverified. ${compatibilityNotice}`);
  progress = { ...progress, notice: '', phase: 'sending', frames_sent: 10 };
  await expect(page.locator('[data-tone-phase]')).toHaveText('Sending estimated leading silence.');
  progress = { ...progress, frames_sent: 60 };
  await expect(page.locator('[data-tone-phase]')).toHaveText('Sending estimated tone portion.');
  await expect(page.locator('[data-tone-count]')).toHaveText('60 of 660 Opus packets sent');
  await expect(page.getByRole('progressbar', { name: 'Audio frames sent' })).toHaveAttribute('value', '60');
  progress = { ...progress, frames_sent: 650 };
  await expect(page.locator('[data-tone-phase]')).toHaveText('Sending estimated trailing silence.');
  progress = { ...progress, level: 0 };
  await expect(page.locator('[data-tone-phase]')).toHaveText('Sending silence (0% level).');
  progress = null;
  await expect(page.locator('[data-tone-phase]')).toContainText('Progress unavailable');
  progress = { phase: 'draining', codec: 'opus', device_id: 'fixture-horn', frames_sent: 660, total_frames: 660, duration: 12, level: 25 };
  await expect(page.locator('[data-tone-phase]')).toContainText('All frames sent');
  release();
  await expect(page.getByRole('alert')).toContainText('Audio test failed');
  await expect(play).toBeEnabled();
  const completedRequests = progressRequests;
  await page.waitForTimeout(1200);
  expect(progressRequests).toBe(completedRequests);
  await page.getByRole('button', { name: 'Stop test tone' }).click();
  await expect(page.getByRole('status')).toContainText('No audio test is running');
  expect(await page.evaluate(() => window.__monitorAudio.gain.gain.value)).toBe(0);
});

test('computer monitor plays streamed PCM through Web Audio', async ({ page }, testInfo) => {
  test.skip(testInfo.project.name !== 'chromium', 'Real Web Audio graph is exercised in Chromium.');
  await page.addInitScript(() => {
    const NativeAudioContext = window.AudioContext;
    window.AudioContext = class extends NativeAudioContext {
      constructor() {
        super();
        const analyser = this.createAnalyser();
        analyser.connect(this.destination);
        const makeGain = this.createGain.bind(this);
        this.createGain = () => {
          const gain = makeGain();
          const connect = gain.connect.bind(gain);
          gain.connect = () => connect(analyser);
          return gain;
        };
        window.__monitorAnalyser = analyser;
      }
    };
  });
  await page.routeWebSocket('**/protect/tone-monitor', socket => {
    let active = true;
    socket.onClose(() => { active = false; });
    socket.onMessage(async () => {
      socket.send(JSON.stringify({ type: 'ready' }));
      for (let frame = 0; frame < 100 && active; frame++) {
        const pcm = Buffer.alloc(960);
        for (let i = 0; i < 480; i++) {
          pcm.writeInt16LE(Math.round(16000 * Math.sin(2 * Math.PI * 440 * (frame * 480 + i) / 24000)), i * 2);
        }
        socket.send(pcm);
        await new Promise(resolve => setTimeout(resolve, 20));
      }
    });
  });
  await page.goto('/');
  await page.route('**/settings/protect', route => route.fulfill({
    contentType: 'text/html',
    body: `<article class="device"><form><input name="device_id" value="horn"></form>
      <div data-tone-listener><button type="button" data-tone-listen>Unmute computer monitor</button>
      <p data-tone-listen-status role="status"></p></div></article>`,
  }));
  await fillConnection(page);
  await page.getByRole('button', { name: 'Save connection', exact: true }).click();
  await page.getByRole('button', { name: 'Unmute computer monitor' }).click();
  await expect(page.locator('[data-tone-listen-status]')).toHaveText('Computer monitor ready.');
  await expect.poll(() => page.evaluate(() => {
    const analyser = window.__monitorAnalyser;
    const samples = new Float32Array(analyser.fftSize);
    analyser.getFloatTimeDomainData(samples);
    return Math.max(...samples.map(Math.abs));
  }), { timeout: 5000 }).toBeGreaterThan(0.01);
  await page.getByRole('button', { name: 'Mute computer monitor' }).click();
  await expect.poll(() => page.evaluate(() => {
    const analyser = window.__monitorAnalyser;
    const samples = new Float32Array(analyser.fftSize);
    analyser.getFloatTimeDomainData(samples);
    return Math.max(...samples.map(Math.abs));
  }), { timeout: 5000 }).toBeLessThan(0.001);
});

test('tone progress reports an unknown outcome if the test request fails', async ({ page }) => {
  await page.goto('/');
  await page.route('**/settings/protect', route => route.fulfill({
    contentType: 'text/html',
    body: `<article><form action="/protect/test-tone" hx-post="/protect/test-tone" hx-target="#workspace" data-tone-form>
      <input name="device_id" value="horn"><button type="submit">Play test tone</button></form>
      <div data-tone-progress hidden><p data-tone-phase role="status"></p>
        <progress aria-label="Audio frames sent" max="1" value="0"></progress><p data-tone-count></p></div></article>`,
  }));
  await page.route('**/protect/tone-status', route => route.fulfill({
    json: { phase: 'arming', device_id: 'horn', frames_sent: 0, total_frames: 53 },
  }));
  await page.route('**/protect/test-tone', route => route.abort());
  await fillConnection(page);
  await page.getByRole('button', { name: 'Save connection', exact: true }).click();
  await page.getByRole('button', { name: 'Play test tone' }).click();
  await expect(page.locator('[data-tone-phase]')).toContainText('audio status is unknown');
  await expect(page.getByRole('progressbar', { name: 'Audio frames sent' })).toBeHidden();
});

test('tone progress resumes for an already active test and stops polling after it ends', async ({ page }) => {
  await page.goto('/');
  let requests = 0;
  let running = true;
  await page.route('**/protect/tone-status', route => {
    requests++;
    return route.fulfill({ json: running
      ? { phase: 'sending', codec: 'opus', device_id: 'horn', frames_sent: 70, total_frames: 160, duration: 2, level: 20 }
      : { phase: 'idle' } });
  });
  await page.route('**/settings/protect', route => route.fulfill({
    contentType: 'text/html',
    body: `<article>
      <form data-tone-form data-tone-active><input name="device_id" value="horn"></form>
      <div data-tone-progress hidden><p data-tone-phase role="status"></p>
        <progress aria-label="Audio frames sent" max="1" value="0"></progress><p data-tone-count></p></div>
    </article>`,
  }));
  await fillConnection(page);
  await page.getByRole('button', { name: 'Save connection', exact: true }).click();
  await expect(page.locator('[data-tone-phase]')).toHaveText('Sending estimated tone portion.');
  await expect(page.locator('[data-tone-count]')).toHaveText('70 of 160 Opus packets sent');
  running = false;
  await expect(page.locator('[data-tone-phase]')).toHaveText('No test is running; the previous result is unavailable.');
  const completedRequests = requests;
  await page.waitForTimeout(1200);
  expect(requests).toBe(completedRequests);
});

test('forms work without JavaScript', async ({ browser, baseURL }, testInfo) => {
  const context = await browser.newContext({
    baseURL, javaScriptEnabled: false, storageState: testInfo.project.use.storageState,
  });
  try {
    const page = await context.newPage();
    await page.goto('/');
    await fillConnection(page);
    await page.getByRole('button', { name: 'Save connection' }).click();
    await expect(page.getByRole('status')).toContainText('Connection saved.');
    await expect(page.getByLabel('Protect password', { exact: true })).toHaveValue('');
  } finally {
    await context.close();
  }
});
