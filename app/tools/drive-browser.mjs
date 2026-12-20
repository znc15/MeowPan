import assert from 'node:assert/strict';
import { spawn, execFileSync } from 'node:child_process';
import { once } from 'node:events';
import { mkdtempSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { DatabaseSync } from 'node:sqlite';
import { createServer } from 'node:net';
import { setTimeout as delay } from 'node:timers/promises';
import puppeteer from 'puppeteer-core';

export async function withTestDrive(run, { worker = false } = {}) {
  const vite = 'http://localhost:5183';
  const tmp = mkdtempSync(join(tmpdir(), 'meowpan-drive-'));
  const dbFile = join(tmp, 'test.db');
  const exe = join(tmp, process.platform === 'win32' ? 'browse.exe' : 'browse');
  let server, background, browser, db;
  try {
    execFileSync('go', ['build', '-o', exe, './cmd/meowpan'], {
      cwd: '../server',
      stdio: 'inherit',
    });
    const socket = createServer().listen(0, '127.0.0.1');
    await once(socket, 'listening');
    const addr = '127.0.0.1:' + socket.address().port;
    socket.close();
    await once(socket, 'close');
    const launch = (role) =>
      spawn(exe, ['--role=' + role, '--web-mode=api-only', '--addr=' + addr], {
        cwd: '../server',
        windowsHide: true,
        env: {
          ...Object.fromEntries(
            Object.entries(process.env).filter(([key]) => !/^(MEOWPAN_|DATABASE_URL)/i.test(key)),
          ),
          MEOWPAN_DATA_DIR: tmp,
          MEOWPAN_DATABASE_URL: dbFile,
          MEOWPAN_BASE_URL: vite,
        },
        stdio: ['ignore', 'ignore', 'inherit'],
      });
    server = launch(worker ? 'all' : 'api');
    function startWorker() {
      assert(!worker && !background);
      background = launch('worker');
    }
    const api = 'http://localhost:' + addr.split(':')[1];
    for (let i = 0; i < 100; ++i) {
      if (server.exitCode !== null) throw Error('API exited before startup');
      if (
        await fetch(api + '/api/v1/bootstrap')
          .then((r) => r.ok)
          .catch(() => false)
      )
        break;
      await delay(100);
    }
    assert.equal(server.exitCode, null);
    db = new DatabaseSync(dbFile, { open: true });
    assert.equal(db.prepare('SELECT COUNT(*) AS n FROM users').get().n, 0);
    browser = await puppeteer.launch({
      executablePath:
        process.env.CHROME_PATH || 'C:/Program Files/Google/Chrome/Application/chrome.exe',
      headless: true,
    });
    const page = await browser.newPage();
    await page.setViewport({ width: 1440, height: 900 });
    const queries = [],
      errors = [];
    page.on('pageerror', (e) => errors.push(e.message));
    await page.setRequestInterception(true);
    page.on('request', (r) => {
      const u = new URL(r.url());
      if (u.pathname.startsWith('/api/')) {
        if (u.pathname === '/api/v1/browse' || u.pathname === '/api/v1/files') queries.push(u);
        return r.continue({ url: api + u.pathname + u.search });
      }
      return r.continue();
    });
    page.setDefaultTimeout(9000);
    await page.goto(vite, { waitUntil: 'networkidle2' });
    await run({ page, browser, db, vite, queries, errors, tmp, apiOrigin: api, startWorker });
  } finally {
    await browser?.close();
    db?.close();
    for (const proc of [background, server]) {
      if (proc && proc.exitCode === null && !proc.signalCode) {
        proc.kill();
        await once(proc, 'exit');
      }
    }
    rmSync(tmp, { recursive: true, force: true, maxRetries: 3 });
  }
}
