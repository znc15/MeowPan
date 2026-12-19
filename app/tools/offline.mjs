// Run with Vite on localhost:5183. Only synthetic files and local downloaders are used.
import assert from 'node:assert/strict';
import { once } from 'node:events';
import { createServer } from 'node:http';
import { mkdirSync, writeFileSync } from 'node:fs';
import { basename, join } from 'node:path';
import { withTestDrive } from './drive-browser.mjs';

await withTestDrive(
  async ({ page, db, errors, queries, tmp, vite }) => {
    const mount = join(tmp, 'node');
    mkdirSync(mount);
    let transfers = 0,
      done = false,
      paused = false,
      recovered = false;
    const running = new Map();
    const rpc = createServer(async (req, res) => {
      let data = '';
      for await (const chunk of req) data += chunk;
      const { method, params } = JSON.parse(data);
      const reply = (result) => res.end(JSON.stringify({ result }));
      if (req.url === '/down' && !recovered) {
        res.writeHead(503);
        res.end();
        return;
      }
      switch (method) {
        case 'aria2.getVersion':
          return reply({ version: '1.37' });
        case 'aria2.addUri':
        case 'aria2.addTorrent': {
          const { gid, dir } = params.at(-1);
          running.set(gid, dir);
          transfers++;
          if (req.url === '/drive') {
            const root = join(mount, basename(dir));
            mkdirSync(root);
            writeFileSync(join(root, '会议纪要.txt'), 'hello');
          }
          return reply(gid);
        }
        case 'aria2.forcePause':
          paused = true;
          return reply(params[0]);
        case 'aria2.unpause':
          paused = false;
          return reply(params[0]);
        case 'aria2.tellStatus': {
          const dir = running.get(params[0]);
          return reply({
            status: done ? 'complete' : paused ? 'paused' : 'active',
            totalLength: '5',
            completedLength: done ? '5' : '2',
            files: [{ path: dir + '/会议纪要.txt', length: '5' }],
          });
        }
        default:
          errors.push(method);
          res.writeHead(400);
          res.end();
      }
    });
    rpc.listen(0, '127.0.0.1');
    await once(rpc, 'listening');
    try {
      const wait = (selector) => page.waitForSelector(selector, { visible: true });
      const click = async (selector) => (await wait(selector)).click();
      const byText = (selector, text) => selector + ' ::-p-text(' + text + ')';
      const shot = async (name) => {
        if (!process.env.BROWSE_SHOTS) return;
        await page.waitForFunction(() =>
          document
            .getAnimations()
            .every(
              (a) => a.effect.getTiming().iterations === Infinity || a.playState !== 'running',
            ),
        );
        await page.screenshot({ path: join(process.env.BROWSE_SHOTS, 'offline-' + name + '.png') });
      };
      const url = 'http://127.0.0.1:' + rpc.address().port;
      const fixture = await page.evaluate(
        async (url, mount) => {
          const { api, requestData } = await import('/src/lib/api.ts');
          await api.auth.register({
            email: 'offline@example.test',
            name: '网盘管理',
            password: crypto.randomUUID() + 'A1a',
          });
          const folder = await api.files.createFolder({
            parent_id: 'root',
            display_name: '项目资料',
          });
          const add = async (name, path, region) => {
            const { id } = await requestData('/api/v1/admin/offline-nodes', {
              method: 'POST',
              body: {
                engine: 'aria2',
                name,
                endpoint: url + path,
                remote_dir: '/downloads',
                mount_path: path === '/direct' ? '' : mount,
                region,
                enabled: true,
                speed_limit_kbps: 2048,
              },
            });
            return id;
          };
          const bad = await add('备用服务器', '/down', '华东');
          const good = await add('上海下载站', '/drive', '华东');
          const direct = await add('节点专用', '/direct', '华南');
          return { folder: folder.id, bad, good, direct };
        },
        url,
        mount,
      );
      const tasks = [];
      let nodeRequests = 0;
      page.on('request', (r) => {
        const path = new URL(r.url()).pathname;
        if (path === '/api/v1/jobs/offline-nodes') nodeRequests++;
        if (path === '/api/v1/jobs/offline' && r.method() === 'POST')
          tasks.push(JSON.parse(r.postData()));
      });
      await page.reload({ waitUntil: 'networkidle2' });
      await click('#new-action-btn');
      await click('#menu-offline-download');
      const form = '.mp-offline-form';
      const submit = form + ' .mp-button';
      const picker = form + ' [aria-label="执行节点"]';
      const magnet = 'magnet:?xt=urn:btih:0123456789012345678901234567890123456789';
      await wait(form);
      await shot('http');
      assert.equal(nodeRequests, 0);
      const before = queries.length;
      await page.type(form + ' input[type=url]', magnet);
      await wait(picker);
      assert.equal(await page.$eval(picker, (e) => e.innerText.trim()), '自动选择');
      assert.equal(queries.length, before);
      await click(form + ' [aria-label="目标文件夹"]');
      await click(form + ' button[title="项目资料"]');
      await click(form + ' [aria-label="目标文件夹"]');
      await shot('auto');
      await click(picker);
      await click(byText('[role=listbox]', '备用服务器'));
      await page.setViewport({ width: 390, height: 844 });
      await shot('picked');
      await click(submit);
      const card = 'article[data-job-id]';
      await wait(card + '[data-status=running]');
      await page.waitForFunction(() => document.body.innerText.includes('上海下载站'));
      await shot('task');
      assert.equal(tasks[0].mode, 'drive');
      assert.equal(tasks[0].node_id, fixture.bad);
      assert.equal(tasks[0].parent_id, fixture.folder);
      assert.equal(tasks[0].policy_id, undefined);
      await click('[data-pause-job]');
      await wait(card + '[data-status=paused]');
      await click('[data-retry-job]');
      await wait(card + '[data-status=running]');
      done = true;
      await wait(card + '[data-status=succeeded]');
      assert.equal(transfers, 1);
      const stored = db
        .prepare('SELECT parent_id FROM nodes WHERE display_name=?')
        .get('会议纪要.txt');
      assert.equal(stored.parent_id, fixture.folder);
      await shot('success');
      await click('#inline-new-task-btn');
      await click(byText(form, '种子文件'));
      await wait(picker);
      await click(byText(form, '仅保存在节点'));
      await page.$eval(form + ' .mp-torrent', (label) => {
        const dt = new DataTransfer();
        dt.items.add(new File(['d4:name4:test' + 'e'], '会议.torrent'));
        label.dispatchEvent(new DragEvent('drop', { bubbles: true, dataTransfer: dt }));
      });
      await shot('torrent');
      assert.equal(await page.$(form + ' [aria-label="目标文件夹"]'), null);
      await click(submit);
      await page.waitForFunction(
        () => document.querySelectorAll('article[data-status=succeeded]').length === 2,
      );
      assert.equal(tasks[1].mode, 'node');
      assert.equal(tasks[1].node_id, undefined);
      assert.equal(tasks[1].parent_id, undefined);
      assert.ok(tasks[1].torrent_base64);
      assert.equal(transfers, 2);
      assert.equal(db.prepare("select count(*) n from nodes where kind='file'").get().n, 1);
      await page.setViewport({ width: 1330, height: 860 });
      await shot('list');
      await click('[data-task-filter=failed]');
      await page.waitForFunction(
        () =>
          !document.querySelector('article[data-job-id]') &&
          document.body.innerText.includes('没有匹配'),
      );
      await click('[data-task-filter=completed]');
      await page.waitForFunction(
        () => document.querySelectorAll('article[data-status=succeeded]').length === 2,
      );
      await page.goto(vite + '/admin/tasks', { waitUntil: 'networkidle2' });
      await wait('.task-jobs');
      await page.waitForFunction(() =>
        document.querySelector('.task-jobs')?.innerText.includes('上海下载站'),
      );
      await shot('admin');
      await click(byText('.adm-tasks', '下载节点'));
      await click(byText('.task-nodes', '检测已启用节点'));
      await wait(byText('.task-nodes', '重试失败项'));
      await page.setViewport({ width: 390, height: 844 });
      await shot('admin-failure');
      const health = () =>
        db.prepare('SELECT health FROM offline_nodes WHERE id=?').get(fixture.bad).health;
      assert.equal(health(), 'offline');
      recovered = true;
      const [retry] = await Promise.all([
        page.waitForResponse((res) => res.url().endsWith('/' + fixture.bad + '/probe')),
        click(byText('.task-nodes', '重试失败项')),
      ]);
      assert.equal(retry.status(), 200);
      await page.waitForFunction(
        () =>
          !document.querySelector('.task-nodes')?.innerText.includes('重试失败项') &&
          document.querySelector('.task-nodes')?.innerText.includes('备用服务器') &&
          !document.querySelector('.task-nodes')?.innerText.includes('离线'),
      );
      assert.equal(health(), 'online');
      await page.setViewport({ width: 1330, height: 860 });
      await shot('recovered');
      console.log('Passed: task filters, admin batch probes, failure and recovery.');

      assert.deepEqual(errors, []);
      console.log(
        'Passed: lazy HTTP dialog, drive-mode fallback, target folder, pause/resume without duplicate transfers and node-only torrent submission.',
      );
    } finally {
      rpc.closeAllConnections();
      rpc.close();
    }
  },
  { worker: true },
);
