import { execFileSync } from 'node:child_process';
import { cpSync, existsSync, mkdirSync, readFileSync, rmSync } from 'node:fs';
import { join, resolve } from 'node:path';

const root = process.cwd();
const appDir = resolve(root, 'app');
const serverDir = resolve(root, 'server');
const embedDistDir = resolve(serverDir, 'web', 'dist');
const outDir = resolve(root, 'dist', 'release');

function parseArg(name, def = '') {
  const prefix = `--${name}=`;
  const hit = process.argv.find((a) => a.startsWith(prefix));
  return hit ? hit.slice(prefix.length) : def;
}

const goos = parseArg('goos', process.platform === 'win32' ? 'windows' : process.platform);
const goarch = parseArg('goarch', { x64: 'amd64', ia32: '386' }[process.arch] ?? process.arch);
const { version } = JSON.parse(readFileSync(join(root, 'package.json'), 'utf8'));
const apiOnly = process.argv.includes('--api-only');
const skipWebBuild = process.argv.includes('--skip-web-build');

mkdirSync(outDir, { recursive: true });

// 1. Sync OpenAPI 3.1 contract into server/web/openapi.yaml for single-binary embed
cpSync(resolve(root, 'api', 'openapi.yaml'), resolve(serverDir, 'web', 'openapi.yaml'));

// 2. Build React SPA and copy into server/web/dist for Cloudreve-style embed
if (!apiOnly) {
  if (!skipWebBuild) {
    console.log('[1/3] Building frontend SPA (app/dist)...');
    execFileSync(process.platform === 'win32' ? 'npm.cmd' : 'npm', ['run', 'build'], {
      cwd: appDir,
      stdio: 'inherit',
      shell: process.platform === 'win32',
    });
  }
  console.log('[2/3] Embedding app/dist into server/web/dist...');
  if (existsSync(embedDistDir)) {
    rmSync(embedDistDir, { recursive: true, force: true });
  }
  cpSync(resolve(appDir, 'dist'), embedDistDir, { recursive: true });
}

// 3. Build single Go binary
const ext = goos === 'windows' ? '.exe' : '';
const suffix = apiOnly ? '-api-only' : '';
const outFile = join(outDir, `meowpan-${goos}-${goarch}${suffix}${ext}`);
const buildArgs = ['build', '-trimpath', `-ldflags=-s -w -X main.version=${version}`];
if (!apiOnly) {
  buildArgs.push('-tags', 'embedweb');
}
buildArgs.push('-o', outFile, './cmd/meowpan');

console.log(
  `[3/3] Compiling Go binary (${goos}/${goarch}${apiOnly ? ', api-only' : ', embedded web'})...`,
);
execFileSync('go', buildArgs, {
  cwd: serverDir,
  stdio: 'inherit',
  env: {
    ...process.env,
    CGO_ENABLED: '0',
    GOOS: goos,
    GOARCH: goarch,
  },
});

console.log(`Build succeeded: ${outFile}`);
