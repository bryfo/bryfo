import { defineConfig, devices } from '@playwright/test';

const explicitBaseURL = process.env.BRYFO_BASE_URL?.trim();
const defaultViteURL = 'http://127.0.0.1:4173';
const baseURL = explicitBaseURL || defaultViteURL;

export default defineConfig({
  testDir: './e2e',
  fullyParallel: false,
  forbidOnly: Boolean(process.env.CI),
  retries: process.env.CI ? 2 : 0,
  workers: 1,
  timeout: 30_000,
  expect: {
    timeout: 10_000,
  },
  reporter: process.env.CI
    ? [['list'], ['html', { open: 'never', outputFolder: 'playwright-report' }]]
    : [['list']],
  use: {
    baseURL,
    locale: 'en-US',
    headless: true,
    viewport: { width: 1440, height: 900 },
    screenshot: 'only-on-failure',
    trace: 'retain-on-failure',
    video: 'retain-on-failure',
    actionTimeout: 10_000,
  },
  webServer: explicitBaseURL
    ? undefined
    : {
        command: 'pnpm exec vite --host 127.0.0.1 --port 4173 --strictPort',
        url: defaultViteURL,
        reuseExistingServer: !process.env.CI,
        timeout: 60_000,
      },
  projects: [
    {
      name: 'chromium',
      use: { ...devices['Desktop Chrome'] },
    },
  ],
});
