import { readFileSync, readdirSync, statSync } from 'node:fs';
import { join, resolve } from 'node:path';

const root = process.cwd();
const specPath = resolve(root, 'api/openapi.yaml');
const raw = readFileSync(specPath, 'utf8');

const errors = [];
if (!raw.includes('openapi: 3.1.0')) {
  errors.push('Missing openapi: 3.1.0 header');
}
if (!raw.includes('url: /api/v1')) {
  errors.push('Missing /api/v1 server url');
}

// 1. Check unique operationIds
const opIds = [...raw.matchAll(/^\s+operationId:\s*(\S+)/gm)].map((m) => m[1]);
const seen = new Set();
for (const id of opIds) {
  if (seen.has(id)) errors.push(`Duplicate operationId: ${id}`);
  seen.add(id);
}

// 2. Parse declared method + path pairs from openapi.yaml
const specOps = new Set();
let currentPath = null;
for (const line of raw.split(/\r?\n/)) {
  const pathMatch = line.match(/^  (\/[^:\s]+):\s*$/);
  if (pathMatch) {
    currentPath = pathMatch[1];
    continue;
  }
  if (/^[a-zA-Z]/.test(line)) {
    currentPath = null;
    continue;
  }
  if (currentPath) {
    const methodMatch = line.match(/^    (get|post|put|patch|delete|head|options):\s*$/);
    if (methodMatch) {
      specOps.add(`${methodMatch[1].toUpperCase()} /api/v1${currentPath}`);
    }
  }
}

// 3. Scan Go source files for registered /api/v1/ routes and verify 100% route parity
function walkGo(dir, out = []) {
  for (const name of readdirSync(dir)) {
    const full = join(dir, name);
    const st = statSync(full);
    if (st.isDirectory()) walkGo(full, out);
    else if (name.endsWith('.go') && !name.endsWith('_test.go')) out.push(full);
  }
  return out;
}

const codeOps = new Set();
for (const file of walkGo(resolve(root, 'server'))) {
  const src = readFileSync(file, 'utf8');
  for (const m of src.matchAll(
    /mux\.Handle(?:Func)?\(\s*"(GET|POST|PUT|PATCH|DELETE)\s+(\/api\/v1\/[^"]+)"/g,
  )) {
    codeOps.add(`${m[1]} ${m[2]}`);
  }
}

for (const op of codeOps) {
  if (!specOps.has(op)) {
    errors.push(`Route registered in Go code missing from api/openapi.yaml: ${op}`);
  }
}
for (const op of specOps) {
  if (!codeOps.has(op)) {
    errors.push(`Operation declared in api/openapi.yaml not registered in Go code: ${op}`);
  }
}

// 4. Check required standard error codes per Section 4.3
const requiredCodes = [
  'INVALID_ARGUMENT',
  'SESSION_EXPIRED',
  'PERMISSION_DENIED',
  'RESOURCE_NOT_FOUND',
  'NAME_CONFLICT',
  'QUOTA_EXCEEDED',
  'VERSION_CONFLICT',
  'DRIVE_REAUTH_REQUIRED',
  'RATE_LIMITED',
  'PROVIDER_ERROR',
  'STORAGE_UNAVAILABLE',
  'CURSOR_EXPIRED',
];
for (const code of requiredCodes) {
  if (!raw.includes(`- ${code}`)) {
    errors.push(`Missing standard error code in openapi.yaml: ${code}`);
  }
}

const domainPath = resolve(root, 'server/internal/domain/types.go');
const domainRaw = readFileSync(domainPath, 'utf8');
for (const code of requiredCodes) {
  if (!domainRaw.includes(`"${code}"`)) {
    errors.push(`Error code ${code} missing in server/internal/domain/types.go`);
  }
}

if (errors.length > 0) {
  console.error('OpenAPI contract check FAILED:\n- ' + errors.join('\n- '));
  process.exit(1);
}
console.log(
  `OpenAPI contract check PASSED (${opIds.length} unique operationIds, ${codeOps.size}/${specOps.size} /api/v1 routes in 100% parity, ${requiredCodes.length} error codes verified)`,
);
