// Run from app/ with Vite on localhost:5183. The HTTP service and worker are independent.
import { setTimeout as delay } from 'node:timers/promises';
import assert from 'node:assert/strict';
import { join } from 'node:path';
import { withTestDrive } from './drive-browser.mjs';

await withTestDrive(async ({ page, db, errors, vite }) => {
  const see = (selector) => page.waitForSelector(selector, { visible: true });
  const click = async (selector) => {
    await see(selector);
    await page.click(selector);
  };
  const text = (selector) =>
    page.$eval(selector, (el) => (el.textContent ?? '').replace(/\s+/g, ' ').trim());
  const gone = (selector) =>
    page.waitForFunction((sel) => !document.querySelector(sel), {}, selector);
  const closeTransfer = async () => {
    const button = await page.$('#transfer-close-btn');
    if (
      button &&
      (await page.evaluate((el) => Boolean(el.offsetWidth || el.offsetHeight), button))
    ) {
      await button.click();
      await page.waitForFunction(() => !document.querySelector('#transfer-widget'));
    }
  };
  const buttonParts = (action) =>
    page.$eval(`[data-task-bulk-action="${action}"]`, (el) =>
      Array.from(el.querySelectorAll('span')).map((part) => part.textContent.trim()),
    );
  const statusOf = (id) => db.prepare('SELECT status FROM jobs WHERE id=?').get(id)?.status;
  const waitStatus = async (ids, status) => {
    for (let i = 0; i < 120; i++) {
      if (ids.every((id) => statusOf(id) === status)) return;
      await delay(100);
    }
    throw Error(
      `Timed out waiting for ${ids.join(', ')} to become ${status}: ${ids.map(statusOf).join(', ')}`,
    );
  };
  const waitPage = (number) =>
    page.waitForFunction(
      (n) =>
        document.querySelector('.mp-pagination [aria-current="page"]')?.textContent.trim() ===
          String(n) && document.querySelectorAll('article[data-job-id]').length > 0,
      {},
      number,
    );
  const noOverflow = async () => {
    const over = await page.evaluate(() => {
      const selectors =
        'body,.mp-tasks,.mp-task-bulk,.mp-task-failures,.mp-task,.mp-popup,#modal-box';
      return Array.from(document.querySelectorAll(selectors))
        .filter((el) => el.scrollWidth > el.clientWidth + 2)
        .map((el) => [el.id || el.className, el.scrollWidth, el.clientWidth]);
    });
    assert.deepEqual(over, []);
  };
  const shot = async (name) => {
    await noOverflow();
    if (!process.env.BROWSE_SHOTS) return;
    await page.evaluate(() =>
      Promise.all(
        document
          .getAnimations()
          .filter((a) => a.effect.getTiming().iterations !== Infinity)
          .map((a) => a.finished.catch(() => {})),
      ),
    );
    await page.screenshot({ path: join(process.env.BROWSE_SHOTS, `task-bulk-${name}.png`) });
  };
  const installPauseFailure = (jobId) =>
    page.evaluate((id) => {
      const realFetch = window.fetch.bind(window);
      let failed = false;
      window.fetch = (input, init) => {
        const url =
          typeof input === 'string' ? input : input instanceof URL ? input.href : input.url;
        if (!failed && url.includes('/api/v1/jobs/' + encodeURIComponent(id) + '/pause')) {
          failed = true;
          return Promise.reject(new TypeError('Failed to fetch'));
        }
        return realFetch(input, init);
      };
    }, jobId);

  const passwordA = 'TaskBulk-' + crypto.randomUUID() + 'Aa1';
  const emailA = 'bulk@example.test';
  await page.goto(vite, { waitUntil: 'networkidle2' });
  const fixture = await page.evaluate(
    async ({ email, name, password }) => {
      const { api } = await import('/src/lib/api.ts');
      await api.auth.register({ email, name, password });
      const source = await api.files.createFolder({
        parent_id: 'root',
        display_name: '任务批量源',
      });
      const target = await api.files.createFolder({
        parent_id: 'root',
        display_name: '任务批量目标',
      });
      let firstFile = '';
      const jobs = [];
      for (let i = 1; i <= 13; i++) {
        const file = await api.files.createMarkdown({
          parent_id: source.id,
          name: `批量任务-${i}.md`,
          content: `task ${i}`,
        });
        if (!firstFile) firstFile = file.id;
        const created = await api.files.copy(
          file.id,
          { target_parent_id: target.id },
          undefined,
          1,
        );
        if (!created.job_id) throw Error('background copy did not return a job');
        jobs.push(created.job_id);
      }
      return { source: source.id, target: target.id, firstFile, jobs };
    },
    { email: emailA, name: '任务测试', password: passwordA },
  );

  const ordered = db
    .prepare('SELECT id FROM jobs ORDER BY created_at DESC, id DESC')
    .all()
    .map((row) => row.id);
  assert.equal(ordered.length, 13);
  const succeeded = ordered[12];
  const failed = ordered[11];
  db.prepare("UPDATE jobs SET status='succeeded', progress=100, stage='publish' WHERE id=?").run(
    succeeded,
  );
  db.prepare(
    "UPDATE jobs SET status='failed', error_code='JOB_FAILED', error_message='源文件已变更' WHERE id=?",
  ).run(failed);

  await page.reload({ waitUntil: 'networkidle2' });
  await click('#sidebar [data-nav="tasks"]');
  await see('.mp-tasks');
  await closeTransfer();
  await page.waitForFunction(() => document.querySelectorAll('article[data-job-id]').length === 10);

  assert.equal(await text('.mp-task-bulk-count'), '可选 10 项');
  const page1Selectable = await page.$$eval('input[data-task-select]:not(:disabled)', (els) =>
    els.map((el) => el.dataset.taskSelect),
  );
  assert.equal(page1Selectable.length, 10);
  const first = page1Selectable[0];
  await click(`input[data-task-select="${first}"]`);
  await see('[data-task-bulk-selected]');
  assert.equal(await text('[data-task-bulk-selected]'), '已选 1 项');
  assert.deepEqual(await buttonParts('pause'), ['暂停', '1']);
  assert.deepEqual(await buttonParts('retry'), ['继续 / 重试', '0']);
  assert.equal(await page.$eval('[data-task-bulk-action="retry"]', (el) => el.disabled), true);
  assert.deepEqual(await buttonParts('cancel'), ['取消', '1']);
  assert.equal(await page.$eval('[data-task-select-page]', (el) => el.indeterminate), true);
  await shot('page1-selected');

  await click('[aria-label="下一页"]');
  await waitPage(2);
  assert.equal(await text('.mp-task-bulk-count'), '可选 2 项');
  assert.equal(await text('[data-task-bulk-selected]'), '已选 1 项');
  const disabledOnPage2 = await page.$$eval('input[data-task-select]:disabled', (els) =>
    els.map((el) => el.dataset.taskSelect),
  );
  assert(disabledOnPage2.includes(succeeded));
  const page2Selectable = await page.$$eval('input[data-task-select]:not(:disabled)', (els) =>
    els.map((el) => el.dataset.taskSelect),
  );
  assert.equal(page2Selectable.length, 2);
  const page2Queued = page2Selectable.find((id) => id !== failed);
  assert(page2Queued);
  await click(`input[data-task-select="${page2Queued}"]`);
  assert.equal(await text('[data-task-bulk-selected]'), '已选 2 项');
  assert.deepEqual(await buttonParts('pause'), ['暂停', '2']);
  assert.deepEqual(await buttonParts('cancel'), ['取消', '2']);

  await click('[data-task-bulk-action="cancel"]');
  await see('[data-task-bulk-confirm="cancel"]');
  assert.match(await text('.mp-popup'), /取消 2 个任务？/);
  await shot('cancel-confirm');
  await click('[data-task-bulk-back]');
  await gone('[data-task-bulk-confirm]');
  assert.equal(statusOf(first), 'queued');
  assert.equal(statusOf(page2Queued), 'queued');

  await click('[data-task-bulk-action="cancel"]');
  await click('[data-task-bulk-confirm="cancel"]');
  await gone('[data-task-bulk-confirm]');
  await waitStatus([first, page2Queued], 'canceled');
  await gone('[data-task-bulk-selected]');
  await page.waitForFunction(() =>
    document.querySelector('#toast-container')?.innerText.includes('已取消 2 个任务'),
  );
  await page.waitForFunction(
    (id) => document.querySelector(`article[data-job-id="${id}"]`)?.dataset.status === 'canceled',
    {},
    page2Queued,
  );

  await click(`input[data-task-select="${page2Queued}"]`);
  await click('[aria-label="上一页"]');
  await waitPage(1);
  assert.equal(await text('[data-task-bulk-selected]'), '已选 1 项');
  await click(`input[data-task-select="${first}"]`);
  assert.deepEqual(await buttonParts('retry'), ['继续 / 重试', '2']);
  assert.equal(await page.$eval('[data-task-bulk-action="pause"]', (el) => el.disabled), true);
  assert.equal(await page.$eval('[data-task-bulk-action="cancel"]', (el) => el.disabled), true);
  await click('[data-task-bulk-action="retry"]');
  assert.equal(await page.$('[data-task-bulk-confirm]'), null);
  await waitStatus([first, page2Queued], 'queued');
  await gone('[data-task-bulk-selected]');

  await click(`input[data-task-select="${first}"]`);
  await click('[aria-label="下一页"]');
  await waitPage(2);
  await click(`input[data-task-select="${page2Queued}"]`);
  assert.equal(await text('[data-task-bulk-selected]'), '已选 2 项');
  await installPauseFailure(page2Queued);
  await click('[data-task-bulk-action="pause"]');
  await see('[data-task-bulk-confirm="pause"]');
  assert.match(await text('.mp-popup'), /暂停 2 个任务？/);
  await click('[data-task-bulk-confirm="pause"]');
  await gone('[data-task-bulk-confirm]');
  await see('[data-task-failures]');
  assert.match(await text('[data-task-failures]'), /1 项操作失败/);
  assert.match(await text('[data-task-failures]'), /请检查网络连接后重试/);
  await see(`[data-task-retry-failure="${page2Queued}"]`);
  assert.equal(statusOf(first), 'paused');
  assert.equal(statusOf(page2Queued), 'queued');
  assert.equal(await text('[data-task-bulk-selected]'), '已选 1 项');
  assert.deepEqual(await buttonParts('pause'), ['暂停', '1']);
  await shot('partial-failure');

  await click(`[data-task-retry-failure="${page2Queued}"]`);
  await gone('[data-task-failures]');
  await waitStatus([first, page2Queued], 'paused');
  await gone('[data-task-bulk-selected]');

  await page.focus(`input[data-task-select="${failed}"]`);
  assert.equal(await page.evaluate(() => document.activeElement?.dataset?.taskSelect), failed);
  const newJob = await page.evaluate(
    async ({ fileId, target }) => {
      const { api } = await import('/src/lib/api.ts');
      await api.bootstrap();
      const created = await api.files.copy(fileId, { target_parent_id: target }, undefined, 1);
      return created.job_id;
    },
    { fileId: fixture.firstFile, target: fixture.target },
  );
  assert(newJob);
  await page.waitForFunction(() => document.querySelectorAll('article[data-job-id]').length === 4);
  assert.equal(await page.evaluate(() => document.activeElement?.dataset?.taskSelect), failed);
  await closeTransfer();

  await click('[data-set-locale="en-US"]');
  await page.waitForFunction(() => document.documentElement.lang === 'en-US');
  await page.waitForFunction(() =>
    document.querySelector('.mp-task-bulk-select')?.textContent?.includes('Select page'),
  );
  const englishCount = await page.$eval('input[data-task-select-page]', (el) => !el.disabled);
  assert(englishCount);
  await click(`input[data-task-select="${failed}"]`);
  assert.equal(await text('[data-task-bulk-selected]'), '1 selected');
  assert.deepEqual(await buttonParts('pause'), ['Pause', '0']);
  assert.deepEqual(await buttonParts('retry'), ['Resume / Retry', '1']);
  assert.deepEqual(await buttonParts('cancel'), ['Cancel', '0']);
  assert.equal(await text('[data-task-bulk-clear]'), 'Clear');
  await click('[data-task-bulk-clear]');
  await gone('[data-task-bulk-selected]');

  await click('[data-set-locale="zh-CN"]');
  await page.waitForFunction(() => document.documentElement.lang === 'zh-CN');
  await click('[aria-label="上一页"]');
  await waitPage(1);
  await page.waitForFunction(
    (id) => Boolean(document.querySelector(`input[data-task-select="${id}"]`)),
    {},
    newJob,
  );
  await closeTransfer();

  await page.setViewport({ width: 390, height: 844 });
  await click(`input[data-task-select="${newJob}"]`);
  await see('[data-task-bulk-selected]');
  await shot('mobile-selected');
  await installPauseFailure(newJob);
  await click('[data-task-bulk-action="pause"]');
  await see('[data-task-bulk-confirm="pause"]');
  await shot('mobile-confirm');
  const modalWidth = await page.$eval('#modal-box', (el) => ({
    width: el.getBoundingClientRect().width,
    viewport: window.innerWidth,
  }));
  assert(modalWidth.width <= modalWidth.viewport);
  await click('[data-task-bulk-confirm="pause"]');
  await gone('[data-task-bulk-confirm]');
  await see('[data-task-failures]');
  const hitTargets = await page.evaluate(() =>
    Array.from(
      document.querySelectorAll(
        '[data-task-bulk-action], [data-task-retry-failure], .mp-task-bulk-select',
      ),
    ).map((el) => {
      const rect = el.getBoundingClientRect();
      return { label: el.textContent?.trim(), height: rect.height, width: rect.width };
    }),
  );
  for (const target of hitTargets) {
    assert(target.height >= 40, `${target.label} is only ${target.height}px high`);
    assert(target.width > 0, `${target.label} has no width`);
  }
  await shot('mobile-failure');
  await click(`[data-task-retry-failure="${newJob}"]`);
  await gone('[data-task-failures]');
  await waitStatus([newJob], 'paused');
  await gone('[data-task-bulk-selected]');

  await page.setViewport({ width: 1440, height: 900 });
  const passwordB = 'TaskBulk-' + crypto.randomUUID() + 'Bb2';
  const emailB = 'bulk-two@example.test';
  const jobB = await page.evaluate(
    async ({ email, name, password }) => {
      const { api } = await import('/src/lib/api.ts');
      await api.bootstrap();
      await api.auth.logout();
      await api.auth.register({ email, name, password });
      const source = await api.files.createFolder({
        parent_id: 'root',
        display_name: '第二用户源',
      });
      const target = await api.files.createFolder({
        parent_id: 'root',
        display_name: '第二用户目标',
      });
      const file = await api.files.createMarkdown({
        parent_id: source.id,
        name: '第二用户任务.md',
        content: 'two',
      });
      const created = await api.files.copy(file.id, { target_parent_id: target.id }, undefined, 1);
      return created.job_id;
    },
    { email: emailB, name: '第二用户', password: passwordB },
  );
  assert(jobB);
  await page.reload({ waitUntil: 'networkidle2' });
  await click('#sidebar [data-nav="tasks"]');
  await see('.mp-tasks');
  await closeTransfer();
  await page.waitForFunction(
    (id) => Boolean(document.querySelector(`input[data-task-select="${id}"]`)),
    {},
    jobB,
  );
  await click(`input[data-task-select="${jobB}"]`);
  assert.equal(await text('[data-task-bulk-selected]'), '已选 1 项');

  await page.evaluate(
    async ({ email, password }) => {
      const { api } = await import('/src/lib/api.ts');
      await api.bootstrap();
      await api.auth.logout();
      await api.auth.login({ email, password });
    },
    { email: emailA, password: passwordA },
  );
  await page.reload({ waitUntil: 'networkidle2' });
  await click('#sidebar [data-nav="tasks"]');
  await see('.mp-tasks');
  await closeTransfer();
  await page.waitForFunction(() => document.querySelectorAll('article[data-job-id]').length > 0);
  assert.equal(await page.$('[data-task-bulk-selected]'), null);
  assert.equal(await page.$$eval('input[data-task-select]:checked', (els) => els.length), 0);
  assert.deepEqual(errors, []);
  console.log(
    'Passed: cross-page selection, action eligibility counts, confirmations, partial failure retry, SSE focus, i18n, mobile and user switch.',
  );
});
