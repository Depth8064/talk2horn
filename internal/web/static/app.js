const toneMonitors = new WeakMap();

document.addEventListener('error', event => {
  if (!event.target.matches?.('[data-tone-preview-player]')) return;
  const error = event.target.closest('[data-tone-preview]')?.querySelector('[data-tone-preview-error]');
  if (error) error.hidden = false;
}, true);
document.addEventListener('play', event => {
  if (!event.target.matches?.('[data-tone-preview-player]')) return;
  const error = event.target.closest('[data-tone-preview]')?.querySelector('[data-tone-preview-error]');
  if (error) error.hidden = true;
}, true);

function monitorTone(form, resuming = false) {
  if (toneMonitors.has(form)) return toneMonitors.get(form);
  const display = form.closest('article.device')?.querySelector('[data-tone-progress]') ?? form.parentElement.querySelector('[data-tone-progress]');
  const phase = display.querySelector('[data-tone-phase]');
  const count = display.querySelector('[data-tone-count]');
  const bar = display.querySelector('progress');
  const preview = form.closest('article.device')?.querySelector('[data-tone-preview]');
  const player = preview?.querySelector('[data-tone-preview-player]');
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
  if (!resuming && preview && player) {
    player.pause();
    player.removeAttribute('src');
    player.load();
    preview.hidden = true;
    preview.querySelector('[data-tone-preview-error]').hidden = true;
  }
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
        if (status.preview_ready && status.attempt && preview && player) {
          const source = `/protect/tone-preview?attempt=${encodeURIComponent(status.attempt)}`;
          if (player.getAttribute('src') !== source) player.setAttribute('src', source);
          preview.hidden = false;
        }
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