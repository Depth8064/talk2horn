import { defineConfig, devices } from '@playwright/test';
import { randomUUID } from 'node:crypto';
import { mkdirSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

const baseURL = 'http://127.0.0.1:18080';
const runID = process.env.TALK2HORN_TEST_RUN_ID ?? randomUUID();
if (!/^[0-9a-f-]{36}$/.test(runID)) throw new Error('Invalid test run identifier');
process.env.TALK2HORN_TEST_RUN_ID = runID;
const dataDirectory = join(tmpdir(), `talk2horn-tests-${runID}`);
mkdirSync(dataDirectory, { recursive: true, mode: 0o700 });
const storageState = join(dataDirectory, 'browser-state.json');

export default defineConfig({
  testDir: './tests',
  fullyParallel: true,
  forbidOnly: true,
  retries: 0,
  workers: 2,
  timeout: 30_000,
  reporter: [['list'], ['html', { open: 'never' }]],
  globalSetup: './tests/setup.js',
  globalTeardown: './tests/teardown.js',
  metadata: { dataDirectory, storageState },
  use: {
    baseURL,
    trace: 'retain-on-failure',
    screenshot: 'only-on-failure',
    storageState,
  },
  webServer: {
    command: 'go run ./cmd/server',
    url: `${baseURL}/healthz`,
    env: {
      APP_ADDR: '127.0.0.1:18080',
      APP_DATA_DIR: dataDirectory,
      APP_ADMIN_PASSWORD: 'browser-only-bootstrap-password',
      APP_ADMIN_PASSWORD_FILE: '',
      APP_COOKIE_SECURE: 'false',
    },
    reuseExistingServer: false,
    timeout: 60_000,
  },
  projects: [
    { name: 'js', testMatch: 'js/**/*.spec.js' },
    {
      name: 'chromium',
      testMatch: 'e2e/**/*.spec.js',
      use: { ...devices['Desktop Chrome'] },
    },
    {
      name: 'firefox',
      testMatch: 'e2e/**/*.spec.js',
      use: { ...devices['Desktop Firefox'] },
    },
    {
      name: 'webkit',
      testMatch: 'e2e/**/*.spec.js',
      use: { ...devices['Desktop Safari'] },
    },
    {
      name: 'mobile-chromium',
      testMatch: 'e2e/**/*.spec.js',
      use: { ...devices['Pixel 7'] },
    },
  ],
});