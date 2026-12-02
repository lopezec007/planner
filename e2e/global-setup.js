// The sample data every test starts from (scripts/seed.sh), given to the
// users playwright.config.js made, through the instance that runs as Evan.
import { execFileSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';

export default async function globalSetup() {
  const root = join(dirname(fileURLToPath(import.meta.url)), '..');
  execFileSync(join(root, 'scripts', 'seed.sh'), [process.env.PLANNER_E2E_BASE], { stdio: 'inherit' });
}
