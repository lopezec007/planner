// Playwright config. Resets a scratch database, adds the users the sample
// data is given to, builds the planner binary, starts it on a random port and
// seeds it through scripts/seed.sh (global-setup.js) before the tests.
//
// There is no portal in front of the app here, so nobody logs in: the binary
// is told who every request is from (-dev-user). Three servers:
//
//   PORT       planner as Evan: what the tests' pages and `request` talk to
//   PORT + 1   prefix-proxy.js: the Evan instance again, mounted at /planner/
//              as the portal mounts it (prefix.spec.js)
//   PORT + 2   planner as Sam, on the same database: a test's page becomes
//              Sam's with fixtures.js become()
//
// Two projects, on the same servers and database: every spec runs in
// Chromium and again in Firefox. `--project=firefox` runs one browser alone.
//
// Needs PLANNER_E2E_DATABASE_URL: a PostgreSQL database whose name ends in
// _e2e, which each run wipes (cmd/devtool refuses any other name), e.g.
//
//   createdb planner_e2e
//   PLANNER_E2E_DATABASE_URL='postgres:///planner_e2e?host=/var/run/postgresql' npx playwright test
import { defineConfig } from '@playwright/test';
import { mkdtempSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

const DSN = process.env.PLANNER_E2E_DATABASE_URL;
if (!DSN) throw new Error('Set PLANNER_E2E_DATABASE_URL to a scratch database whose name ends in _e2e (it is wiped on every run).');

// A random port and a per-run binary path let several checkouts run e2e at once.
// This file is evaluated again in each worker process, so the chosen values
// are pinned into the environment on first evaluation and reused afterwards.
if (!process.env.PLANNER_E2E_PORT) process.env.PLANNER_E2E_PORT = String(20000 + Math.floor(Math.random() * 10000));
if (!process.env.PLANNER_E2E_DIR) process.env.PLANNER_E2E_DIR = mkdtempSync(join(tmpdir(), 'planner-e2e-'));
const PORT = Number(process.env.PLANNER_E2E_PORT);
const PREFIX_PORT = PORT + 1, SAM_PORT = PORT + 2;
const bin = join(process.env.PLANNER_E2E_DIR, 'planner');
process.env.PLANNER_E2E_BASE = `http://127.0.0.1:${PORT}`;
process.env.PLANNER_E2E_PREFIX_BASE = `http://127.0.0.1:${PREFIX_PORT}`;
process.env.PLANNER_E2E_SAM_BASE = `http://127.0.0.1:${SAM_PORT}`;

const serve = (port, user) => `${bin} -addr 127.0.0.1:${port} -db "${DSN}" -backup-dir off -dev-user ${user}`;

export default defineConfig({
  testDir: './tests',
  timeout: 30_000,
  fullyParallel: false,
  workers: 1,
  reporter: [['list']],
  globalSetup: './global-setup.js',
  use: {
    baseURL: process.env.PLANNER_E2E_BASE,
    viewport: { width: 1500, height: 900 },
    screenshot: 'only-on-failure',
  },
  webServer: [
    {
      // Evan's instance prepares the database and builds the binary Sam's runs too.
      command: `cd .. && go run ./cmd/devtool reset "${DSN}" && go run ./cmd/devtool users "${DSN}" Evan Sam Alex && go build -o ${bin} . && ${serve(PORT, 'Evan')}`,
      url: `${process.env.PLANNER_E2E_BASE}/api/version`,
      reuseExistingServer: false,
      timeout: 180_000,
    },
    {
      // Started once Evan's answers (the binary exists and the schema is in place).
      command: `until curl -sf ${process.env.PLANNER_E2E_BASE}/api/version >/dev/null; do sleep 0.3; done; ${serve(SAM_PORT, 'Sam')}`,
      url: `${process.env.PLANNER_E2E_SAM_BASE}/api/version`,
      reuseExistingServer: false,
      timeout: 180_000,
    },
    {
      command: `node prefix-proxy.js ${PREFIX_PORT} ${PORT} /planner`,
      url: `${process.env.PLANNER_E2E_PREFIX_BASE}/ZZPING`,
      reuseExistingServer: false,
    },
  ],
  projects: [
    { name: 'chromium', use: { browserName: 'chromium' } },
    // Form controls have different intrinsic sizes in Firefox (row heights
    // once drifted there only), and it is the browser the suite is used in.
    { name: 'firefox', use: { browserName: 'firefox' } },
  ],
});
