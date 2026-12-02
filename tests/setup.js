import { request, expect } from '@playwright/test';
import { chmod } from 'node:fs/promises';

export default async function setup(config) {
  const context = await request.newContext({ baseURL: 'http://127.0.0.1:18080' });
  try {
    const login = await context.post('/login', {
      form: { username: 'admin', password: 'browser-only-bootstrap-password' },
      maxRedirects: 0,
    });
    expect(login.status()).toBe(303);
    expect(login.headers().location).toBe('/password');
    const page = await context.get('/password');
    const csrf = /name="csrf" value="([^"]+)"/.exec(await page.text())?.[1];
    expect(csrf).toBeTruthy();
    const changed = await context.post('/password', {
      form: {
        csrf,
        current_password: 'browser-only-bootstrap-password',
        new_password: 'browser-only-replacement-password',
        confirm_password: 'browser-only-replacement-password',
      },
      maxRedirects: 0,
    });
    expect(changed.status()).toBe(303);
    expect(changed.headers().location).toBe('/');
    await context.storageState({ path: config.metadata.storageState });
    await chmod(config.metadata.storageState, 0o600);
  } finally {
    await context.dispose();
  }
}
