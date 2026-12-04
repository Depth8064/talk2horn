document.addEventListener('htmx:beforeRequest', event => {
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
  const status = document.querySelector('[data-diagnostics-status]');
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