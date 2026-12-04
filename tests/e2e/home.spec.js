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
