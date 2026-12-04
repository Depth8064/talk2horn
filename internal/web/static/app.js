document.addEventListener('htmx:beforeRequest', event => {
  const code = event.detail.elt.closest('form')?.querySelector('input[name="mfa_code"]');
  if (code) code.value = '';
  const error = document.querySelector('#request-error');
  if (error) {
    error.hidden = true;
    error.textContent = '';
  }
});

document.addEventListener('htmx:beforeSwap', event => {
  if ([422, 429, 502].includes(event.detail.xhr.status)) {
    event.detail.shouldSwap = true;
    event.detail.isError = false;
  }
});

for (const event of ['htmx:responseError', 'htmx:sendError', 'htmx:timeout']) {
  document.addEventListener(event, () => {
    const error = document.querySelector('#request-error');
    if (error) {
      error.textContent = 'Unable to complete the request. Reload to check the saved state, then try again.';
      error.hidden = false;
    }
  });
}