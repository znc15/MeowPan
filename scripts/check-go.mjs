import { execFileSync } from 'node:child_process';
import { resolve } from 'node:path';

const fix = process.argv.includes('--fix');
const serverDir = resolve(process.cwd(), 'server');

function run(cmd, args, cwd) {
  return execFileSync(cmd, args, { cwd, encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'] });
}

try {
  run('go', ['version'], serverDir);
} catch {
  console.error('Missing required tool: go (Go 1.22+ expected). Cannot skip backend checks.');
  process.exit(1);
}

if (fix) {
  run('gofmt', ['-w', '.'], serverDir);
  console.log('gofmt -w completed');
} else {
  const unformatted = run('gofmt', ['-l', '.'], serverDir).trim();
  if (unformatted) {
    console.error('Unformatted Go files (run npm run check:fix):\n' + unformatted);
    process.exit(1);
  }
}

try {
  execFileSync('go', ['vet', './...'], { cwd: serverDir, stdio: 'inherit' });
} catch {
  console.error('go vet failed');
  process.exit(1);
}

console.log('Go format & vet checks PASSED');
