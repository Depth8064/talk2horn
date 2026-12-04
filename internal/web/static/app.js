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