// Node 24 + Go. From the repository root:
//   node app/tools/browse-load.mjs --ref ab52339 --seconds 60
//   node app/tools/browse-load.mjs --seconds 900
import assert from 'node:assert/strict';
import { execFileSync, spawn } from 'node:child_process';
import { once } from 'node:events';
import { cpSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { createServer } from 'node:net';
import { availableParallelism, cpus, tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { DatabaseSync } from 'node:sqlite';
import { setTimeout as delay } from 'node:timers/promises';
import { parseArgs } from 'node:util';

const { values } = parseArgs({
  options: {
    ref: { type: 'string' },
    seconds: { type: 'string', default: '60' },
    'pause-ms': { type: 'string', default: '250' },
    help: { type: 'boolean' },
  },
});
if (values.help) {
  console.log(`node app/tools/browse-load.mjs [--ref COMMIT] [--seconds 60] [--pause-ms 250]
Build an isolated server from git archive (requires tar) or the current server sources.
20 sessions, one request at a time per session, pause after each response (minimum 100 ms).
Use --seconds 900 for the design 8.4 window. JSON on stdout, progress on stderr.`);
  process.exit(0);
}
const seconds = Number(values.seconds);
const pause = Number(values['pause-ms']);
assert(Number.isSafeInteger(seconds) && seconds >= 1, 'Expected positive integer seconds');
assert(Number.isSafeInteger(pause) && pause >= 100, 'Expected --pause-ms >= 100');
const root = resolve(import.meta.dirname, '../..');
const users = 20;
const limit = 50;
const stop = new AbortController();
for (const sig of ['SIGINT', 'SIGTERM']) process.once(sig, () => stop.abort());

function build(tmp, exe) {
  const cwd = join(tmp, 'server');
  let source = 'working tree';
  if (values.ref) {
    const git = (...args) => execFileSync('git', args, { cwd: root, encoding: 'utf8' }).trim();
    source = git('rev-parse', '--verify', '--end-of-options', values.ref + '^{commit}');
    const archive = join(tmp, 'server.tar');
    git('archive', '--format=tar', '--output=' + archive, source, '--', 'server');
    execFileSync('tar', ['-xf', archive], { cwd: tmp });
  } else {
    for (const path of ['go.mod', 'go.sum', 'cmd', 'internal', 'migrations', 'web']) {
      cpSync(join(root, 'server', path), join(cwd, path), {
        recursive: true,
        filter: (src) => src !== join(root, 'server/web/dist'),
      });
    }
  }
  console.error('Building server:', source);
  execFileSync('go', ['build', '-p', '2', '-o', exe, './cmd/meowpan'], { cwd, stdio: 'inherit' });
  return { source, go: execFileSync('go', ['version'], { cwd, encoding: 'utf8' }).trim() };
}

async function waitForAPI(server, origin) {
  for (let i = 0; i < 150; i++) {
    stop.signal.throwIfAborted();
    assert.equal(server.exitCode, null, 'API exited before startup');
    const res = await fetch(origin + '/healthz', { signal: AbortSignal.timeout(2000) }).catch(
      () => null,
    );
    if (res?.ok) {
      const { data } = await res.json();
      assert.equal(data.role, 'api');
      assert.equal(data.dialect, 'sqlite');
      return;
    }
    await delay(100);
  }
  throw Error('Local API startup timed out');
}

async function register(origin, index) {
  const name = '成员' + String(index).padStart(2, '0');
  const res = await fetch(origin + '/api/v1/auth/register', {
    method: 'POST',
    headers: { Origin: origin, 'Content-Type': 'application/json' },
    body: JSON.stringify({
      email: `load${index}@example.test`,
      name,
      password: crypto.randomUUID() + 'Aa7',
    }),
    signal: AbortSignal.any([stop.signal, AbortSignal.timeout(10000)]),
  });
  assert.equal(res.status, 201, 'Registration failed: HTTP ' + res.status);
  const cookie = res.headers
    .getSetCookie()
    .map((s) => s.split(';')[0])
    .join('; ');
  assert(cookie.includes('meowpan_session='));
  return { name, cookie, uid: (await res.json()).data.user.id, size: index < 8 ? 10000 : 1500 };
}

// Each account has one folder and 99 files at root. Match names in both locations.
// Resolve the expected order independently of SQLite, including timestamp ties.
function seed(db, clients) {
  db.exec('BEGIN');
  const insert = db.prepare(`INSERT INTO nodes(id, space_id, owner_id, parent_id, display_name,
    normalized_name, kind, file_type, size_bytes, policy_id, tags_json, custom_meta_json,
    created_at, updated_at)
    VALUES (?, 'personal', ?, ?, ?, ?, ?, ?, ?, 'pol-local', ?, ?, '2026-01-01T00:00:00Z', ?)`);
  let serial = 0;
  const nextID = () => 'nod-00000000-0000-4000-8000-' + String(++serial).padStart(12, '0');
  for (const [index, client] of clients.entries()) {
    const { uid, name, size } = client;
    const folder = nextID();
    const tag = '待审-' + name;
    insert.run(
      folder,
      uid,
      'root',
      '项目',
      '项目',
      'folder',
      'folder',
      0,
      '[]',
      '{}',
      '2026-01-01T00:00:00Z',
    );
    const files = [];
    for (let i = 1; i <= size + 99; i++) {
      const id = nextID();
      const parent = i <= size ? folder : 'root';
      const filename = `${name}-${i % 10 === 0 ? '月报' : '记录'}-${i}.md`;
      const rank = (i * 37) % 1000;
      const updated = new Date(Date.UTC(2026, 0, 1, 0, 0, rank)).toISOString();
      insert.run(
        id,
        uid,
        parent,
        filename,
        filename,
        'file',
        'doc',
        ((i % 500) + 1) * 1024,
        i % 11 === 0 ? JSON.stringify([tag]) : '[]',
        i % 23 === 0 ? '{"author":"编辑组"}' : '{}',
        updated,
      );
      files.push({ id, parent, i, rank });
    }
    files.sort((a, b) => b.rank - a.rank || b.i - a.i);
    const list = files.filter((f) => f.parent === folder);
    const hits = files.filter((f) => f.i % 10 === 0);
    const other = clients[(index + 1) % clients.length];
    function page(mode, rows, number = 1, q) {
      const params = new URLSearchParams({ limit, sort_by: 'updated_at', sort_dir: 'desc' });
      if (q) {
        params.set('scope', 'all');
        params.set('q', q);
      } else {
        params.set('scope', 'folder');
        params.set('parent_id', folder);
        params.set('with_tags', 'true');
      }
      if (number > 1) params.set('page', number);
      const offset = (number - 1) * limit;
      return {
        mode,
        path: '/api/v1/browse?' + params,
        total: rows.length,
        offset,
        items: rows.slice(offset, offset + limit),
        tags: q ? [] : [tag],
      };
    }
    const first = page('list', list);
    const hit = page('hit', hits, 1, '月报');
    client.cycle = [
      first,
      page('list', list, 2),
      hit,
      first,
      page('list', list, size / limit / 2),
      hit,
      page('hit', hits, 2, '月报'),
      first,
      page('list', list, size / limit),
      page('miss', [], 1, other.name),
    ];
    client.probes = [
      page('hit', hits, Math.ceil(hits.length / limit), '月报'),
      page(
        'hit',
        files.filter((f) => f.i % 11 === 0),
        1,
        '待审',
      ),
      page(
        'hit',
        files.filter((f) => f.i % 23 === 0),
        1,
        '编辑组',
      ),
    ];
  }
  assert.equal(db.prepare('SELECT count(*) AS n FROM nodes').get().n, 100000);
  db.exec('COMMIT');
}

function validate({ data, page }, expected) {
  assert.equal(page.total, expected.total, 'total');
  assert.equal(page.offset, expected.offset, 'offset');
  assert.equal(page.has_more, expected.offset + limit < expected.total, 'has_more');
  assert.deepEqual(page.tags, expected.tags, 'folder tags');
  assert.equal(data.length, expected.items.length, 'page length');
  for (const [i, item] of expected.items.entries()) {
    assert.equal(data[i].id, item.id, 'owner, membership or order at row ' + i);
    assert.equal(data[i].parent_id, item.parent, 'parent');
  }
}

async function browse(origin, client, query) {
  let status = 0;
  const start = performance.now();
  try {
    const res = await fetch(origin + query.path, {
      headers: { Cookie: client.cookie },
      signal: AbortSignal.any([stop.signal, AbortSignal.timeout(10000)]),
    });
    status = res.status;
    const body = await res.text();
    const ms = performance.now() - start;
    if (status !== 200) throw Error('HTTP ' + status);
    validate(JSON.parse(body), query);
    return { ms, status };
  } catch (err) {
    stop.signal.throwIfAborted();
    return { status, error: `${client.name} ${query.path}: ${err.message}` };
  }
}

function percentiles(times) {
  times.sort((a, b) => a - b);
  const p = (fraction) =>
    times.length ? +times[Math.ceil(times.length * fraction) - 1].toFixed(2) : null;
  return { p50_ms: p(0.5), p95_ms: p(0.95) };
}

async function baselines(origin, tmp) {
  const loopback = [],
    writes = [],
    reads = [];
  const file = join(tmp, 'io.bin');
  const block = Buffer.alloc(1024 * 1024, 1);
  for (let i = 0; i < 20; i++) {
    const start = performance.now();
    const res = await fetch(origin + '/healthz');
    assert(res.ok);
    await res.text();
    const sent = performance.now();
    loopback.push(sent - start);
    writeFileSync(file, block, { flush: true });
    const written = performance.now();
    writes.push(written - sent);
    readFileSync(file);
    reads.push(performance.now() - written);
  }
  return {
    n: 20,
    healthz_with_ping: percentiles(loopback),
    write_flush_1MiB: percentiles(writes),
    cached_read_1MiB: percentiles(reads),
  };
}

async function measure(origin, clients) {
  console.error('Warming up and checking every account...');
  await Promise.all(
    clients.map(async (client) => {
      for (const query of [...client.cycle, ...client.probes]) {
        const result = await browse(origin, client, query);
        if (result.error) throw Error(result.error);
        await delay(pause);
      }
    }),
  );
  console.error(`Measuring ${seconds}s with ${users} users, ${pause}ms pause per response...`);
  const samples = [];
  const started = new Date().toISOString();
  const start = performance.now();
  const end = start + seconds * 1000;
  let last = start;
  await Promise.all(
    clients.map(async (client, index) => {
      // Offset users within the same ten-request mix, rather than alternating list/search bursts.
      let step = index * 3;
      while (performance.now() < end) {
        const query = client.cycle[step++ % client.cycle.length];
        const result = await browse(origin, client, query);
        last = performance.now();
        samples.push({ mode: query.mode, size: client.size, ...result });
        if (last + pause >= end) break;
        await delay(pause);
      }
    }),
  );
  const elapsed = (Math.max(last, end) - start) / 1000;
  function summary(rows) {
    const good = rows.filter((r) => !r.error);
    const errors = rows.filter((r) => r.status >= 500).length;
    return {
      requests: rows.length,
      ok: good.length,
      http_5xx: errors,
      pct_5xx: rows.length ? +((100 * errors) / rows.length).toFixed(4) : null,
      other_errors: rows.length - good.length - errors,
      ok_per_s: +(good.length / elapsed).toFixed(2),
      ...percentiles(good.map((r) => r.ms)),
    };
  }
  const list = samples.filter((r) => r.mode === 'list');
  const search = samples.filter((r) => r.mode !== 'list');
  const results = {
    all: summary(samples),
    list: summary(list),
    search: summary(search),
    hit: summary(search.filter((r) => r.mode === 'hit')),
    miss: summary(search.filter((r) => r.mode === 'miss')),
  };
  for (const size of [10000, 1500]) {
    results['list_' + size] = summary(list.filter((r) => r.size === size));
    results['search_' + size] = summary(search.filter((r) => r.size === size));
  }
  const { all } = results;
  const within = (row, ms) => row.ok > 0 && row.p95_ms <= ms;
  const targets = {
    list_p95_le_300: within(results.list, 300),
    large_list_p95_le_300: within(results.list_10000, 300),
    search_p95_le_800: within(results.search, 800),
    pct_5xx_lt_0_5: all.http_5xx / all.requests < 0.005,
    no_other_errors: !all.other_errors,
  };
  if (!Object.values(targets).every(Boolean)) process.exitCode = 1;
  return {
    started,
    elapsed_s: +elapsed.toFixed(3),
    results,
    targets,
    failures: samples
      .filter((r) => r.error)
      .slice(0, 3)
      .map((r) => r.error),
  };
}

const tmp = mkdtempSync(join(tmpdir(), 'meowpan-browse-load-'));
const exe = join(tmp, process.platform === 'win32' ? 'api.exe' : 'api');
const dbFile = join(tmp, 'load.db');
let server;
try {
  const buildInfo = build(tmp, exe);
  const socket = createServer().listen(0, '127.0.0.1');
  await once(socket, 'listening');
  const addr = '127.0.0.1:' + socket.address().port;
  const origin = 'http://' + addr;
  socket.close();
  await once(socket, 'close');
  server = spawn(exe, ['--role=api', '--web-mode=api-only', '--addr=' + addr], {
    cwd: tmp,
    windowsHide: true,
    stdio: ['ignore', 'ignore', 'inherit'],
    env: {
      ...Object.fromEntries(
        Object.entries(process.env).filter(([k]) => !/^(MEOWPAN_|DATABASE_URL)/i.test(k)),
      ),
      MEOWPAN_DATA_DIR: tmp,
      MEOWPAN_DATABASE_URL: dbFile,
      MEOWPAN_BASE_URL: origin,
    },
  });
  await waitForAPI(server, origin);
  console.error('Registering 20 private sessions and seeding 100,000 nodes...');
  const clients = [];
  const db = new DatabaseSync(dbFile);
  try {
    assert.equal(db.prepare('SELECT COUNT(*) AS n FROM users').get().n, 0);
    for (let i = 0; i < users; i++) clients.push(await register(origin, i));
    seed(db, clients);
  } finally {
    db.close();
  }
  const baseline = await baselines(origin, tmp);
  const report = await measure(origin, clients);
  console.log(
    JSON.stringify(
      {
        ...buildInfo,
        node: process.version,
        platform: process.platform,
        cpu: cpus()[0].model,
        logical_cpus: availableParallelism(),
        database: 'SQLite WAL',
        nodes: 100000,
        folders: '8 x 10000, 12 x 1500; each root also has 99 files',
        users,
        limit,
        cycle: '6 folder with_tags, 3 scope=all name hits, 1 other-owner miss; updated_at desc',
        warmup_requests: clients.reduce((n, c) => n + c.cycle.length + c.probes.length, 0),
        latency: 'Nearest rank, verified 200s, request through body read, before JSON validation',
        seconds,
        pause_ms: pause,
        baseline,
        ...report,
      },
      null,
      2,
    ),
  );
} finally {
  stop.abort();
  if (server && server.exitCode === null && !server.signalCode) {
    server.kill();
    await once(server, 'exit');
  }
  rmSync(tmp, { recursive: true, force: true, maxRetries: 3 });
}
