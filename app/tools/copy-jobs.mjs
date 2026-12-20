// Run from app/ with Vite on localhost:5183. The HTTP service and worker are independent.
import { setTimeout as delay } from 'node:timers/promises';
import assert from 'node:assert/strict';
import { join } from 'node:path';
import { withTestDrive } from './drive-browser.mjs';

await withTestDrive(
  async ({ page, browser, db, apiOrigin, vite, errors, startWorker, queries }) => {
    const see = (p, sel) => p.waitForSelector(sel, { visible: true });
    const click = async (p, sel) => {
      await see(p, sel);
      await p.click(sel);
    };
    const field = (attr, id) => '[data-' + attr + '="' + id + '"]';
    const row = (job, status) =>
      field('transfer-job', job) + (status ? field('status', status) : '');
    const action = (id, name) => row(id) + ' ' + field('transfer-action', name);
    const shot = async (p, name) => {
      await p.evaluate(() =>
        Promise.all(
          document
            .getAnimations()
            .filter((a) => a.effect.getTiming().iterations !== Infinity)
            .map((a) => a.finished.catch(() => {})),
        ),
      );
      const over = await p.evaluate(() =>
        Array.from(
          document.querySelectorAll(
            'body,#transfer-widget,#transfer-list,.mp-task,#share-save-dialog',
          ),
        )
          .filter((el) => el.scrollWidth > el.clientWidth + 2)
          .map((el) => [el.id || el.className, el.scrollWidth, el.clientWidth]),
      );
      assert.deepEqual(over, []);
      const clipped = await p.evaluate(() =>
        [...document.querySelectorAll('[data-transfer-action]')].some((el) => {
          const list = el.closest('#transfer-list').getBoundingClientRect();
          const button = el.getBoundingClientRect();
          return button.left < list.left || button.right > list.right;
        }),
      );
      assert(!clipped);
      if (process.env.BROWSE_SHOTS)
        await p.screenshot({ path: join(process.env.BROWSE_SHOTS, 'jobs-' + name + '.png') });
    };
    const fixture = await page.evaluate(async () => {
      const { api } = await import('/src/lib/api.ts');
      await api.auth.register({
        email: 'sender@example.test',
        name: '林泉',
        password: crypto.randomUUID() + 'Aa3',
      });
      const folder = async (display_name) =>
        (await api.files.createFolder({ parent_id: 'root', display_name })).id;
      const input = await folder('春季调研报告');
      const target = await folder('资料归档');
      for (const name of ['行前清单', '会议记录'])
        await api.files.createMarkdown({ parent_id: input, name, content: '2026' });
      const link = await api.shares.create({ node_ids: [input], collection_name: '资料汇总' });
      return { input, target, link };
    });
    const receipt = (kind) =>
      db.prepare('SELECT id,attempt,status,result_json FROM jobs WHERE kind=?').get(kind);
    const quota = (email) =>
      db
        .prepare(
          'SELECT quota_used_bytes AS used,quota_reserved_bytes AS reserved FROM users WHERE email=?',
        )
        .get(email);
    const sender = 'sender@example.test';
    const receiver = 'reader@example.test';
    await page.reload({ waitUntil: 'networkidle2' });
    await see(page, field('file-id', fixture.input));
    if (!(await page.$('#select-all-cb'))) await page.keyboard.press('v');
    await click(page, field('select-id', fixture.input));
    await click(page, '#batch-copy-btn');
    await click(page, '.move-opt[title="资料归档"]');
    await click(page, '#copy-background');
    await shot(page, 'submit');
    await click(page, '#confirm-copy-btn');
    await see(page, '[data-transfer-job][data-status="queued"]');
    const own = receipt('file_copy').id;
    assert.equal(quota(sender).reserved, 8);
    await click(page, action(own, 'pause'));
    await see(page, row(own, 'paused'));
    await page.reload({ waitUntil: 'networkidle2' });
    await see(page, row(own, 'paused'));
    await shot(page, 'paused');
    await click(page, action(own, 'cancel'));
    await see(page, row(own, 'canceled'));
    assert.equal(quota(sender).reserved, 0);
    await click(page, action(own, 'retry'));
    await see(page, row(own, 'queued'));
    console.log(
      'Copy paused across reload. Cancel released quota with the worker stopped; retry queued.',
    );
    let save;
    const openGuest = async (email) => {
      const context = await browser.createBrowserContext();
      const guest = await context.newPage();
      guest.setDefaultTimeout(11000);
      await guest.setViewport({ width: 390, height: 844, isMobile: true, hasTouch: true });
      guest.on('pageerror', (err) => errors.push(err.message));
      await guest.setRequestInterception(true);
      guest.on('request', (r) => {
        const u = new URL(r.url());
        if (u.pathname.endsWith('/save'))
          save = { path: u.pathname + u.search, body: JSON.parse(r.postData()) };
        return u.pathname.startsWith('/api/')
          ? r.continue({ url: apiOrigin + u.pathname + u.search })
          : r.continue();
      });
      await guest.goto(vite, { waitUntil: 'networkidle2' });
      await guest.evaluate(async (email) => {
        const { api } = await import('/src/lib/api.ts');
        await api.auth.register({
          email,
          name: '方宁',
          password: crypto.randomUUID() + 'Aa3',
        });
      }, email);
      return { context, guest };
    };
    const { context, guest } = await openGuest(receiver);
    await guest.goto(vite + new URL(fixture.link.url, vite).pathname, {
      waitUntil: 'networkidle2',
    });
    await click(guest, '#share-save-btn');
    await see(guest, '#share-save-background');
    await shot(guest, 'pick');
    await click(guest, '#share-save-background');
    assert(await guest.$eval('#share-save-background', (el) => el.checked));
    await click(guest, '#share-save-submit');
    await see(guest, '#share-save-tasks,#share-save-error,#share-save-open');
    assert(
      await guest.$('#share-save-tasks'),
      await guest.$eval('#share-save-dialog', (el) => el.innerText),
    );
    assert(save.path.endsWith('background=1'));
    await shot(guest, 'accepted');
    await click(guest, '#share-save-tasks');
    const other = receipt('share_save').id;
    const task = field('job-id', other);
    await see(guest, task);
    assert(!(await guest.$(field('job-id', own) + ',' + row(own))));
    if (await guest.$('#transfer-close-btn')) await click(guest, '#transfer-close-btn');
    await click(guest, field('pause-job', other));
    await see(guest, task + field('status', 'paused'));
    await shot(guest, 'mobile');
    const offline = 'closed@example.test';
    const closed = await openGuest(offline);
    const [run, hold] = await closed.guest.evaluate(async ({ path, body }) => {
      const { requestData, api } = await import('/src/lib/api.ts');
      await api.bootstrap();
      const submit = async () => (await requestData(path, { method: 'POST', body })).job_id;
      const run = await submit(),
        hold = await submit();
      await requestData('/api/v1/jobs/' + hold + '/pause', { method: 'POST' });
      return [run, hold];
    }, save);
    await closed.context.close();
    assert.equal(quota(offline).reserved, 16);
    const stateOf = (id) => db.prepare('SELECT status FROM jobs WHERE id=?').get(id).status;
    const waitFor = async (id, status) => {
      for (let n = 0; n < 90 && stateOf(id) !== status; n++) await delay(150);
      assert.equal(stateOf(id), status);
    };
    startWorker();
    await see(page, row(own, 'succeeded'));
    assert.equal(stateOf(other), 'paused');
    assert.equal(quota(receiver).reserved, 8);
    await click(guest, field('retry-job', other));
    await see(guest, task + field('status', 'succeeded'));
    await guest.waitForFunction(
      () =>
        document.querySelector('[data-task-filter="active"] .tabular-nums')?.textContent === '0' &&
        document.querySelector('[data-task-filter="completed"] .tabular-nums')?.textContent === '1',
    );
    await page.waitForFunction(
      (sel) => /1\s*项/.test(document.querySelector(sel)?.textContent),
      {},
      field('file-id', fixture.target),
    );
    await shot(guest, 'saved');
    await shot(page, 'queue');
    const info = JSON.parse(receipt('file_copy').result_json);
    assert.equal(info.completed_files, 2);
    assert.equal(info.total_files, 2);
    assert.equal(info.copied_bytes, '8');
    assert.equal(info.parent_id, fixture.target);
    await click(page, action(own, 'locate'));
    await see(page, field('file-id', info.node_id));
    assert(queries.some((u) => u.searchParams.get('locate_id') === info.node_id));
    const result = JSON.parse(
      db.prepare('SELECT result_json FROM jobs WHERE id=?').get(other).result_json,
    );
    await click(guest, field('locate-job', other));
    await see(guest, field('file-id', result.node_id));
    assert.equal(result.display_name, '资料汇总');
    assert.equal(quota(sender).used, 16);
    assert.equal(quota(receiver).used, 8);
    assert.equal(quota(receiver).reserved + quota(sender).reserved, 0);
    await waitFor(run, 'succeeded');
    assert.equal(quota(offline).used, 8);
    assert.equal(quota(offline).reserved, 8);
    await page.evaluate(async (id) => {
      const { api } = await import('/src/lib/api.ts');
      await api.bootstrap();
      await api.shares.revoke(id);
    }, fixture.link.id);
    await waitFor(hold, 'failed');
    assert.equal(quota(offline).reserved, 0);
    assert.equal(quota(offline).used, 8);
    assert.equal(db.prepare('SELECT count(*) n FROM copy_stages').get().n, 0);
    assert.deepEqual(
      db
        .prepare('SELECT job_id,operation_id FROM copy_plans')
        .all()
        .map((r) => [r.job_id, r.operation_id]),
      [[hold, '']],
    );
    assert.deepEqual(errors, []);
    console.log(
      'Three accounts: counts, folder refresh, location, closed-tab save and paused revocation with quota release passed.',
    );
    await context.close();
  },
);
