// Run from app/ while Vite is listening on localhost:5183.
import assert from 'node:assert/strict';
import { join } from 'node:path';
import { withTestDrive } from './drive-browser.mjs';

await withTestDrive(async ({ page, db, vite, errors }) => {
  const wait = (selector) => page.waitForSelector(selector, { visible: true });
  const click = async (selector) => (await wait(selector)).click();
  const text = (scope, label) => scope + ' ::-p-text(' + label + ')';
  const shot = async (name) => {
    if (!process.env.BROWSE_SHOTS) return;
    await page.waitForFunction(() =>
      document
        .getAnimations()
        .every((a) => a.effect.getTiming().iterations === Infinity || a.playState !== 'running'),
    );
    await page.screenshot({ path: join(process.env.BROWSE_SHOTS, 'inbox-' + name + '.png') });
  };
  const bell = 'button[aria-haspopup=dialog][aria-label^=通知]';
  const prompt = 'dialog[open][aria-labelledby="announcement-heading"]';
  const center = 'dialog[open][aria-label="通知"]';
  const created = await page.evaluate(async () => {
    const { api, requestData } = await import('/src/lib/api.ts');
    await api.auth.register({
      email: 'inbox@example.test',
      name: '网盘管理',
      password: crypto.randomUUID() + 'A1a',
    });
    const add = (body) =>
      requestData('/api/v1/admin/announcements', {
        method: 'POST',
        body: { status: 'published', ...body },
      });
    await add({
      group_ids: ['grp-user'],
      title: '其他组',
      content: '非目标用户不可见',
      popup: true,
    });
    const notice = await add({
      title: '存储维护提醒',
      content: '周四凌晨 02:00 至 02:30 将暂停上传。\n已完成的文件可正常下载。',
      pinned: true,
      popup: true,
      group_ids: ['grp-admin'],
    });
    for (let i = 1; i <= 10; i++) await add({ title: '服务更新 ' + i, content: '更新记录 ' + i });
    const folder = await api.files.createFolder({ parent_id: 'root', display_name: '交付资料' });
    const share = await api.shares.create({ node_id: folder.id, expires_in_days: 7 });
    const report = await requestData('/api/v1/public/reports', {
      method: 'POST',
      body: {
        share_id: share.id,
        target: 'share',
        reason: 'other',
        description: 'private reporter evidence',
      },
    });
    return { notice: notice.id, caseId: report.id };
  });
  await page.setViewport({ width: 390, height: 844 });
  await page.reload({ waitUntil: 'networkidle2' });
  await wait(prompt);
  assert.equal(await page.$eval('#announcement-heading', (el) => el.textContent), '存储维护提醒');
  await shot('popup');
  await click(text(prompt, '稍后'));
  await click(bell);
  await click(text('.mp-notify-tabs', '公告'));
  await wait(text(center, '存储维护提醒'));
  await click(text(center, '存储维护提醒'));
  await shot('list');
  await click(text(center, '标为已读'));
  await wait(text(center, '10 条未读'));
  assert.equal(
    db
      .prepare(
        'SELECT count(*) n FROM announcement_receipts WHERE announcement_id=? AND revision=1',
      )
      .get(created.notice).n,
    1,
  );
  await click(center + ' [aria-label="第 2 页"]');
  await wait(text(center, '服务更新 1'));
  assert(!(await page.$eval(center, (el) => el.textContent.includes('非目标用户不可见'))));
  await click(center + ' button[aria-label="关闭"]');
  await page.reload({ waitUntil: 'networkidle2' });
  await wait(bell);
  assert.equal(await page.$(prompt), null);
  await page.goto(vite + '/admin', { waitUntil: 'networkidle2' });
  await wait('.adm-worklist');
  await shot('dashboard-mobile');
  await page.setViewport({ width: 1360, height: 900 });
  await shot('dashboard');
  await click(text('.adm-worklist', '待处理举报'));
  await wait(text('.adm-reports', '交付资料'));
  assert.equal(new URL(page.url()).search, '?status=pending');
  const call = async (path, body) =>
    page.evaluate(
      async (path, body) => {
        const { api, requestData } = await import('/src/lib/api.ts');
        await api.bootstrap();
        await requestData('/api/v1/' + path, { method: 'PATCH', body });
      },
      path,
      body,
    );
  await call('admin/reports/' + created.caseId, {
    status: 'revoked',
    resolution: 'internal memo',
    owner_message: '该分享已暂停访问',
  });
  await page.goto(vite, { waitUntil: 'networkidle2' });
  await click(bell);
  await click(text('.mp-notify-tabs', '收件箱'));
  await click(text(center, '查看处理记录'));
  await wait('textarea[name=reason]');
  assert(
    !(await page.$eval('#main-content', (el) =>
      /private reporter evidence|internal memo/.test(el.innerText),
    )),
  );
  await page.type('textarea[name=reason]', '已补充授权证明');
  await click(text('#main-content', '提交申诉'));
  await wait(text('#main-content', '申诉处理中'));
  await page.goto(vite + '/admin', { waitUntil: 'networkidle2' });
  await click(text('.adm-worklist', '待处理申诉'));
  await wait(text('.adm-reports', '处理申诉'));
  assert.equal(new URL(page.url()).search, '?appeal_status=pending');
  await call('admin/reports/' + created.caseId + '/appeal', {
    status: 'accepted',
    result: '授权已确认',
  });
  await page.goto(vite, { waitUntil: 'networkidle2' });
  await page.setViewport({ width: 390, height: 844 });
  await click(bell);
  await click(text('.mp-notify-tabs', '收件箱'));
  await wait(text(center, '申诉已通过'));
  await shot('decisions');
  await click(text(center, '查看处理记录'));
  await wait(text('#main-content', '授权已确认'));
  await shot('case');
  assert.equal(db.prepare('SELECT count(*) n FROM shares WHERE revoked_at IS NOT NULL').get().n, 1);
  await call('admin/announcements/' + created.notice, { revision: 1, content: '维护已结束' });
  await page.reload({ waitUntil: 'networkidle2' });
  await wait(text(prompt, '维护已结束'));
  await click(text(prompt, '知道了'));
  await page.waitForSelector(prompt, { hidden: true });
  assert.equal(
    db
      .prepare('SELECT count(*) n FROM announcement_receipts WHERE announcement_id=?')
      .get(created.notice).n,
    2,
  );
  await page.evaluate(async () => {
    const { api, requestData } = await import('/src/lib/api.ts');
    await api.bootstrap();
    const now = Date.now();
    await requestData('/api/v1/admin/announcements', {
      method: 'POST',
      body: {
        status: 'published',
        title: '定时公告',
        content: '按时上线',
        popup: true,
        starts_at: new Date(now + 3500).toISOString(),
        ends_at: new Date(now + 6500).toISOString(),
      },
    });
  });
  await page.reload({ waitUntil: 'domcontentloaded' });
  await wait(text(prompt, '按时上线'));
  await page.waitForSelector(prompt, { hidden: true });
  assert.deepEqual(errors, []);
  console.log(
    'Passed: announcement audience, schedule boundaries, version receipts, dashboard filters, decision links and appeal outcome.',
  );
});
