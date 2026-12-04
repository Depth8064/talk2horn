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

test('MFA challenge and rate-limit fragments clear codes and remain usable', async ({ page }) => {
  await page.goto('/');
  await fillConnection(page);
  await page.getByRole('button', { name: 'Save connection' }).click();
  await expect(page.getByRole('status')).toContainText('Connection saved.');
  const csrf = await page.locator('input[name="csrf"]').first().inputValue();
  const generation = await page.locator('input[name="connection_generation"]').inputValue();
  let requests = 0;
  await page.route('**/protect/discover', async route => {
    const form = new URLSearchParams(route.request().postData());
    expect(form.get('csrf')).toBe(csrf);
    expect(form.get('connection_generation')).toBe(generation);
    if (requests > 0) expect(form.get('mfa_code')).toBe('654321');
    if (requests === 2) {
      requests++;
      await route.abort('failed');
      return;
    }
    await route.fulfill({
      status: requests++ === 0 ? 422 : 429,
      contentType: 'text/html',
      body: `<div class="panel-heading"><h2>Protect devices</h2>
        <form action="/protect/discover" method="post" hx-post="/protect/discover" hx-target="#workspace">
          <input type="hidden" name="csrf" value="${csrf}">
          <input type="hidden" name="connection_generation" value="${generation}">
          <label for="mfa-code">Authenticator code</label>
          <input id="mfa-code" name="mfa_code" inputmode="numeric" autocomplete="one-time-code" pattern="[0-9]{6}" maxlength="6" required>
          <button type="submit">Verify and discover</button>
        </form></div><div role="alert">${requests === 1 ? 'Enter a current code.' : 'Too many verification attempts.'}</div>
        <p id="request-error" role="alert" hidden></p>`,
    });
  });
  await page.getByRole('button', { name: 'Discover devices' }).click();
  await expect(page.getByLabel('Authenticator code')).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
  await page.getByLabel('Authenticator code').fill('654321');
  await page.getByRole('button', { name: 'Verify and discover' }).click();
  await expect(page.getByRole('alert')).toContainText('Too many verification attempts.');
  await expect(page.getByLabel('Authenticator code')).toHaveValue('');
  expect(await page.content()).not.toContain('654321');
  const failed = page.waitForEvent('requestfailed', request => request.url().endsWith('/protect/discover'));
  await page.getByLabel('Authenticator code').fill('654321');
  await page.getByRole('button', { name: 'Verify and discover' }).click();
  await failed;
  await expect(page.locator('#request-error')).toContainText('Unable to complete');
  await expect(page.getByLabel('Authenticator code')).toHaveValue('');
  expect(await page.content()).not.toContain('654321');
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
