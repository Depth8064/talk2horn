const toneMonitors = new WeakMap();
const computerMonitor = { device: '', socket: null, context: null, gain: null, enabled: false, ready: false, nextTime: 0, error: '' };

function updateComputerMonitor() {
  const panels = [...document.querySelectorAll('[data-tone-listener]')];
  if (computerMonitor.socket && !panels.some(panel =>
    panel.closest('article.device')?.querySelector('[name="device_id"]')?.value === computerMonitor.device)) {
    closeComputerMonitor('');
    return;
  }
  for (const panel of panels) {
    const device = panel.closest('article.device')?.querySelector('[name="device_id"]')?.value;
    const selected = computerMonitor.device === device;
    const on = selected && computerMonitor.enabled;
    const button = panel.querySelector('[data-tone-listen]');
    button.textContent = on ? 'Mute computer monitor' : 'Unmute computer monitor';
    button.setAttribute('aria-pressed', String(on));
    panel.querySelector('[data-tone-listen-status]').textContent = selected && computerMonitor.error
      ? computerMonitor.error
      : on ? (computerMonitor.ready ? 'Computer monitor ready.' : 'Connecting computer monitor.')
        : 'Computer monitor muted. Unmute and wait until ready before starting a test.';
  }
}

function closeComputerMonitor(message) {
  const socket = computerMonitor.socket;
  computerMonitor.socket = null;
  socket?.close();
  if (computerMonitor.gain) computerMonitor.gain.gain.value = 0;
  computerMonitor.enabled = false;
  computerMonitor.ready = false;
  computerMonitor.error = message;
  computerMonitor.nextTime = 0;
  updateComputerMonitor();
}

document.addEventListener('click', event => {
  const button = event.target.closest('[data-tone-listen]');
  if (!button) return;
  const device = button.closest('article.device').querySelector('[name="device_id"]').value;
  if (computerMonitor.device === device && computerMonitor.socket) {
    computerMonitor.enabled = !computerMonitor.enabled;
    computerMonitor.gain.gain.value = computerMonitor.enabled ? 1 : 0;
    computerMonitor.error = '';
    updateComputerMonitor();
    return;
  }
  closeComputerMonitor('');
  computerMonitor.device = device;
  computerMonitor.enabled = true;
  try {
    const Audio = window.AudioContext || window.webkitAudioContext;
    if (!Audio) throw new Error('Audio unavailable');
    if (!computerMonitor.context) {
      computerMonitor.context = new Audio();
      computerMonitor.gain = computerMonitor.context.createGain();
      computerMonitor.gain.connect(computerMonitor.context.destination);
    }
    computerMonitor.gain.gain.value = 1;
    const resumed = computerMonitor.context.resume();
    const url = new URL('/protect/tone-monitor', window.location.href);
    url.protocol = url.protocol === 'https:' ? 'wss:' : 'ws:';
    const socket = new WebSocket(url);
    computerMonitor.socket = socket;
    socket.binaryType = 'arraybuffer';
    resumed.catch(() => {
      if (computerMonitor.socket === socket) closeComputerMonitor('Computer audio could not start. Check browser permissions and try again.');
    });
    socket.onopen = () => {
      if (computerMonitor.socket === socket) socket.send(JSON.stringify({ device_id: device }));
    };
    socket.onmessage = event => {
      if (computerMonitor.socket !== socket) return;
      if (typeof event.data === 'string') {
        try {
          const message = JSON.parse(event.data);
          if (message.type === 'ready') computerMonitor.ready = true;
          if (message.type === 'end') computerMonitor.nextTime = 0;
          updateComputerMonitor();
        } catch { closeComputerMonitor('Computer monitor received an invalid response.'); }
        return;
      }
      if (!(event.data instanceof ArrayBuffer) || event.data.byteLength !== 960) {
        closeComputerMonitor('Computer monitor received invalid audio.');
        return;
      }
      const context = computerMonitor.context;
      if (context.state !== 'running') {
        closeComputerMonitor('Computer audio stopped. Unmute again to reconnect.');
        return;
      }
      const start = Math.max(context.currentTime + 0.06, computerMonitor.nextTime);
      if (start > context.currentTime + 0.3) {
        closeComputerMonitor('Computer monitor fell behind. Unmute again to reconnect.');
        return;
      }
      const samples = new DataView(event.data);
      const buffer = context.createBuffer(1, 480, 24000);
      const channel = buffer.getChannelData(0);
      for (let i = 0; i < channel.length; i++) channel[i] = samples.getInt16(i * 2, true) / 32768;
      const source = context.createBufferSource();
      source.buffer = buffer;
      source.connect(computerMonitor.gain);
      source.onended = () => source.disconnect();
      source.start(start);
      computerMonitor.nextTime = start + buffer.duration;
    };
    socket.onclose = () => {
      if (computerMonitor.socket === socket) closeComputerMonitor('Computer monitor disconnected. Unmute again to reconnect.');
    };
    socket.onerror = () => {
      if (computerMonitor.socket === socket) closeComputerMonitor('Computer monitor connection failed. Unmute again to reconnect.');
    };
    updateComputerMonitor();
  } catch {
    closeComputerMonitor('Computer audio is unavailable in this browser.');
  }
});
document.addEventListener('htmx:afterSwap', updateComputerMonitor);

function monitorTone(form, resuming = false) {
  if (toneMonitors.has(form)) return toneMonitors.get(form);
  const display = form.closest('article.device')?.querySelector('[data-tone-progress]') ?? form.parentElement.querySelector('[data-tone-progress]');
  const phase = display.querySelector('[data-tone-phase]');
  const count = display.querySelector('[data-tone-count]');
  const bar = display.querySelector('progress');
  const device = form.querySelector('input[name="device_id"]').value;
  const setPhase = message => { if (phase.textContent !== message) phase.textContent = message; };
  const clearProgress = () => { bar.max = 1; bar.value = 0; count.textContent = ''; };
  let stopped = false;
  let timer;
  let request;
  const stop = () => {
    stopped = true;
    clearTimeout(timer);
    request?.abort();
    toneMonitors.delete(form);
  };
  toneMonitors.set(form, stop);
  display.hidden = false;
  bar.hidden = false;
  clearProgress();
  setPhase('Waiting for the server to start the test.');

  async function poll() {
    if (stopped || !form.isConnected) { stop(); return; }
    request = new AbortController();
    const deadline = setTimeout(() => request.abort(), 3000);
    try {
      const response = await fetch('/protect/tone-status', { credentials: 'same-origin', signal: request.signal });
      if (!response.ok || !response.headers.get('Content-Type')?.startsWith('application/json')) {
        throw new Error('Status unavailable');
      }
      const status = await response.json();
      if (stopped || !form.isConnected) return;
      if (status.phase === 'idle') {
        clearProgress();
        setPhase(resuming ? 'No test is running; the previous result is unavailable.' : 'Waiting for the server to start the test.');
        if (resuming) { stop(); return; }
      } else if (status.device_id !== device) {
        clearProgress();
        setPhase('Another horn test is running.');
      } else {
        const messages = {
          preparing: 'Preparing audio.',
          authorizing: 'Authorizing the audio session.',
          connecting: 'Opening the audio session.',
          arming: 'Audio session open; starting pre-roll.',
          transport_ready: 'Audio transport ready; playback is unverified.',
          draining: 'All frames sent; allowing the audio session to drain.',
          stopping: 'Stopping the audio session.',
        };
        let message = messages[status.phase];
        if (status.phase === 'sending') {
          const seconds = status.frames_sent * (status.codec === 'opus' ? 0.02 : 1024 / 24000);
          if (status.level === 0) message = 'Sending silence (0% level).';
          else if (seconds < 0.9) message = 'Sending estimated leading silence.';
          else if (seconds < 0.9 + status.duration) message = 'Sending estimated tone portion.';
          else message = 'Sending estimated trailing silence.';
        }
        if (message && status.notice) message += ` ${status.notice}`;
        setPhase(message ?? 'Audio test status unavailable.');
        bar.max = Math.max(status.total_frames, 1);
        bar.value = status.frames_sent;
        const unit = 'Opus packets';
        count.textContent = status.total_frames ? `${status.frames_sent} of ${status.total_frames} ${unit} sent` : '';
      }
    } catch {
      if (!stopped && form.isConnected) {
        clearProgress();
        setPhase('Progress unavailable; the test may still be running. Use Stop if needed.');
      }
    } finally {
      clearTimeout(deadline);
    }
    if (!stopped) timer = setTimeout(poll, 500);
  }
  poll();
  return stop;
}

function resumeToneMonitors() {
  document.querySelectorAll('[data-tone-form][data-tone-active]').forEach(form => monitorTone(form, true));
}

document.addEventListener('DOMContentLoaded', resumeToneMonitors);
document.addEventListener('htmx:afterSwap', resumeToneMonitors);
document.addEventListener('htmx:beforeRequest', event => {
  const form = event.detail.elt.closest('form');
  if (form?.matches('[data-tone-form]')) {
    const stop = monitorTone(form);
    event.detail.xhr.addEventListener('loadend', () => {
      stop();
      if (form.isConnected) {
        const display = form.closest('article.device')?.querySelector('[data-tone-progress]') ?? form.parentElement.querySelector('[data-tone-progress]');
        display.querySelector('[data-tone-phase]').textContent = 'Request ended; audio status is unknown. Check the error and use Stop if needed.';
        display.querySelector('progress').hidden = true;
        display.querySelector('[data-tone-count]').textContent = '';
      }
    }, { once: true });
  }
  const code = event.detail.elt.closest('form')?.querySelector('input[name="mfa_code"]');
  if (code) code.value = '';
  for (const error of document.querySelectorAll('#request-error, [data-request-error]')) {
    error.hidden = true;
    error.textContent = '';
  }
});

function showVerificationDialog() {
  const dialog = document.querySelector('#protect-mfa-dialog');
  if (dialog?.open && !dialog.matches(':modal')) {
    dialog.close();
    dialog.showModal();
  }
}

document.addEventListener('DOMContentLoaded', showVerificationDialog);
document.addEventListener('htmx:afterSwap', showVerificationDialog);
document.addEventListener('close', event => {
  if (event.target.id === 'protect-mfa-dialog' && !event.target.open) {
    event.target.querySelector('input[name="mfa_code"]').value = '';
  }
}, true);

document.addEventListener('htmx:beforeSwap', event => {
  if ([422, 429, 502].includes(event.detail.xhr.status)) {
    event.detail.shouldSwap = true;
    event.detail.isError = false;
  }
});

for (const event of ['htmx:responseError', 'htmx:sendError', 'htmx:timeout']) {
  document.addEventListener(event, () => {
    const error = document.querySelector('#protect-mfa-dialog:modal [data-request-error]') ?? document.querySelector('#request-error');
    if (error) {
      error.textContent = 'Unable to complete the request. Reload to check the saved state, then try again.';
      error.hidden = false;
    }
  });
}

document.addEventListener('click', async event => {
  const button = event.target.closest('[data-copy-diagnostics]');
  if (!button) return;
  const status = button.closest('[data-report-controls]')?.querySelector('[data-diagnostics-status]') ?? document.querySelector('[data-diagnostics-status]');
  button.disabled = true;
  try {
    if (!navigator.clipboard?.write || typeof ClipboardItem === 'undefined') {
      throw new Error('Clipboard unavailable');
    }
    const report = (async () => {
      const response = await fetch(button.dataset.copyDiagnostics, { credentials: 'same-origin' });
      if (!response.ok || !response.headers.get('Content-Type')?.startsWith('application/json')) {
        throw new Error('Diagnostics unavailable');
      }
      return new Blob([await response.text()], { type: 'text/plain' });
    })();
    await navigator.clipboard.write([new ClipboardItem({ 'text/plain': report })]);
    status.setAttribute('role', 'status');
    status.textContent = 'Sanitized diagnostics copied. Review the report before sharing.';
  } catch {
    status.setAttribute('role', 'alert');
    status.textContent = 'Unable to copy diagnostics. Use Download diagnostics; clipboard access may require HTTPS or browser permission.';
  } finally {
    status.hidden = false;
    button.disabled = false;
  }
});