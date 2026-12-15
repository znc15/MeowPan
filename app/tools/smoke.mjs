import puppeteer from 'puppeteer-core';

const CHROME = 'C:/Program Files/Google/Chrome/Application/chrome.exe';
const URL = 'http://localhost:5183/';

const results = [];
const check = (name, ok, extra = '') => {
  results.push({ name, ok, extra });
  console.log(`${ok ? 'PASS' : 'FAIL'} ${name}${extra ? ` — ${extra}` : ''}`);
};

const browser = await puppeteer.launch({ executablePath: CHROME, headless: true });
const page = await browser.newPage();
await page.setViewport({ width: 1440, height: 900 });
const errors = [];
page.on('pageerror', (error) => errors.push(error.message));
page.on('console', (message) => {
  if (message.type() === 'error' && !message.text().includes('404')) errors.push(message.text());
});
await page.goto(URL, { waitUntil: 'domcontentloaded' });
await page.waitForFunction(() => document.body.dataset.ready === '1');
const text = (selector) => page.$eval(selector, (el) => el.textContent ?? '').catch(() => '');
const click = (selector) => page.click(selector);

// 0. first paint is the marketing home overlay, entering closes it
const homeVisible = await page.evaluate(() => {
  const overlay = document.querySelector('#home-page-overlay');
  return overlay ? getComputedStyle(overlay).display !== 'none' : false;
});
check('首屏展示产品首页', homeVisible);
const enteredWorkspace = await page.evaluate(() => {
  const button = Array.from(document.querySelectorAll('#home-page-overlay button')).find((b) =>
    /进入.*工作台/.test(b.textContent ?? ''),
  );
  button?.dispatchEvent(new MouseEvent('click', { bubbles: true }));
  return Boolean(button);
});
await new Promise((r) => setTimeout(r, 400));
check('点击进入工作台', enteredWorkspace && (await page.$('#drop-zone').then(Boolean)));

await page.evaluate(() => window.__shot({ nav: 'files', theme: 'light' }));
await new Promise((r) => setTimeout(r, 400));

// 1. nav switch
await click('[data-nav="shares"]');
await new Promise((r) => setTimeout(r, 250));
check('sidebar nav 切换到我的分享', (await text('#breadcrumb-bar')).includes('我的分享'));

// 2. back to files + list view
await click('[data-nav="files"]');
await new Promise((r) => setTimeout(r, 250));
await click('#view-list-btn');
await new Promise((r) => setTimeout(r, 250));
check('列表视图渲染表格', await page.$('#main-content table').then(Boolean));

// 2.5 upload a real file through the hidden input
await page.evaluate(() => window.__shot({ nav: 'files', viewMode: 'grid', theme: 'light' }));
await new Promise((r) => setTimeout(r, 300));
const fileInput = await page.$('#hidden-file-input');
if (fileInput) await fileInput.uploadFile('K:/MeowPan/app/tools/fixtures/upload-sample.txt');
await new Promise((r) => setTimeout(r, 3600));
const uploaded = await page.evaluate(() =>
  (document.querySelector('#main-content')?.textContent ?? '').includes('upload-sample.txt'),
);
check('上传文件完成后进入目录', uploaded);

// 2.6 keyboard shortcuts
await page.evaluate(() => {
  if (document.activeElement instanceof HTMLElement) document.activeElement.blur();
});
await page.keyboard.press('KeyV');
await new Promise((r) => setTimeout(r, 250));
const shortcutToList = await page.$('#main-content table').then(Boolean);
await page.keyboard.press('KeyV');
await new Promise((r) => setTimeout(r, 250));
const shortcutToGrid = await page.$('#main-content table').then((found) => !found);
check('V 快捷键切换网格/列表', shortcutToList && shortcutToGrid);

// 3. double click folder enters
await click('#view-grid-btn');
await new Promise((r) => setTimeout(r, 250));
await page.evaluate(() => {
  const card = document.querySelector('#main-content [data-file-id="f-dir-1"]');
  card?.dispatchEvent(new MouseEvent('dblclick', { bubbles: true }));
});
await new Promise((r) => setTimeout(r, 250));
check('双击文件夹进入目录', (await text('#breadcrumb-bar')).includes('设计资产与规范'));

// 4. breadcrumb back to root
await page.evaluate(() => {
  const crumb = document.querySelector('#breadcrumb-bar [data-crumb]');
  crumb?.dispatchEvent(new MouseEvent('click', { bubbles: true }));
});
await new Promise((r) => setTimeout(r, 250));
check('面包屑回退到根目录', (await text('#breadcrumb-bar')).trim().startsWith('我的文件'));

// 5. selection bar
await page.evaluate(() => {
  const box = document.querySelector('#main-content input[data-select-id]');
  box?.dispatchEvent(new MouseEvent('click', { bubbles: true }));
});
await new Promise((r) => setTimeout(r, 200));
const selectionVisible = await page.evaluate(() => {
  const bar = document.querySelector('#selection-bar');
  if (!bar) return false;
  const style = getComputedStyle(bar);
  return style.display !== 'none' && Number.parseFloat(style.opacity || '1') > 0.1;
});
check('勾选后多选条出现', selectionVisible);

// 6. theme toggle
await click('#theme-toggle-btn');
await new Promise((r) => setTimeout(r, 300));
check('主题按钮切到暗色', await page.evaluate(() => document.documentElement.classList.contains('dark')));
await click('#theme-toggle-btn');
await new Promise((r) => setTimeout(r, 300));

// 7. account menu -> settings
await click('#account-btn');
await new Promise((r) => setTimeout(r, 200));
const menuOpen = await page.evaluate(() => {
  const menu = document.querySelector('#account-menu');
  return menu ? getComputedStyle(menu).display !== 'none' : false;
});
check('头像菜单打开', menuOpen);
const settingsClicked = await page.evaluate(() => {
  const target = Array.from(document.querySelectorAll('#account-menu button')).find((b) =>
    (b.textContent ?? '').includes('存储与设置'),
  );
  target?.dispatchEvent(new MouseEvent('click', { bubbles: true }));
  return Boolean(target);
});
await new Promise((r) => setTimeout(r, 300));
check('头像菜单进入存储与设置', settingsClicked && (await text('#breadcrumb-bar')).includes('存储与设置'));

// 8. settings tab chip
const tabClicked = await page.evaluate(() => {
  const chip = document.querySelector('#sub-toolbar [data-settings-tab="appearance"]');
  chip?.dispatchEvent(new MouseEvent('click', { bubbles: true }));
  return Boolean(chip);
});
await new Promise((r) => setTimeout(r, 300));
const appearanceShown = await page.evaluate(() =>
  (document.querySelector('#main-content')?.textContent ?? '').includes('Material You 主题色'),
);
check('设置页外观 tab 切换', tabClicked && appearanceShown);

// 9. share overlay unlock flow
await page.evaluate(() => window.__shot({ overlay: 'share', shareId: 'sh-1', theme: 'light' }));
await new Promise((r) => setTimeout(r, 350));
const locked = await page.$('#unlock-code-input').then(Boolean);
await page.type('#unlock-code-input', '0000');
await page.evaluate(() => {
  document.querySelector('#share-unlock-form')?.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }));
});
await new Promise((r) => setTimeout(r, 300));
const stillLocked = await page.$('#unlock-code-input').then(Boolean);
await page.evaluate(() => {
  const input = document.querySelector('#unlock-code-input');
  if (!input) return;
  const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')?.set;
  setter?.call(input, 'v4k9');
  input.dispatchEvent(new Event('input', { bubbles: true }));
});
await page.evaluate(() => {
  document.querySelector('#share-unlock-form')?.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }));
});
await new Promise((r) => setTimeout(r, 350));
const unlocked = !(await page.$('#unlock-code-input').then(Boolean));
check('分享页错误提取码被拒绝', locked && stillLocked);
check('分享页正确提取码解锁', locked && unlocked);

// 10. command palette
await page.evaluate(() => window.__shot({ nav: 'files', theme: 'light' }));
await new Promise((r) => setTimeout(r, 300));
await page.keyboard.down('Control');
await page.keyboard.press('KeyK');
await page.keyboard.up('Control');
await new Promise((r) => setTimeout(r, 350));
const paletteOpen = await page.$('#cmd-input').then(Boolean);
check('Ctrl+K 打开命令面板', paletteOpen);
const paletteNavigated = await page.evaluate(() => {
  const input = document.querySelector('#cmd-input');
  if (!input) return false;
  const item = Array.from(document.querySelectorAll('#cmd-results button')).find((b) =>
    (b.textContent ?? '').includes('图片'),
  );
  item?.dispatchEvent(new MouseEvent('click', { bubbles: true }));
  return Boolean(item);
});
await new Promise((r) => setTimeout(r, 350));
check('命令面板跳转图片页', paletteNavigated && (await text('#breadcrumb-bar')).includes('图片'));

// 11. new folder through the palette
await page.keyboard.down('Control');
await page.keyboard.press('KeyK');
await page.keyboard.up('Control');
await new Promise((r) => setTimeout(r, 300));
const newFolderOpened = await page.evaluate(() => {
  const item = Array.from(document.querySelectorAll('#cmd-results button')).find((b) =>
    (b.textContent ?? '').includes('新建文件夹'),
  );
  item?.dispatchEvent(new MouseEvent('click', { bubbles: true }));
  return Boolean(item);
});
await new Promise((r) => setTimeout(r, 300));
const folderInput = await page.$('#folder-name-input').then(Boolean);
check('命令面板新建文件夹打开弹窗', newFolderOpened && folderInput);
if (folderInput) {
  await page.type('#folder-name-input', '验收目录');
  await page.evaluate(() => {
    const form = document.querySelector('#folder-name-input')?.closest('form');
    form?.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }));
  });
  await new Promise((r) => setTimeout(r, 400));
}
const folderCreated = await page.evaluate(() =>
  (document.querySelector('#main-content')?.textContent ?? '').includes('验收目录'),
);
check('新建文件夹出现在目录中', folderCreated);

// 12. billing checkout
await page.evaluate(() => window.__shot({ nav: 'billing', theme: 'light' }));
await new Promise((r) => setTimeout(r, 350));
const checkoutOpened = await page.evaluate(() => {
  const button = Array.from(document.querySelectorAll('#main-content button')).find((b) =>
    /续费|升级|扩容/.test(b.textContent ?? ''),
  );
  button?.dispatchEvent(new MouseEvent('click', { bubbles: true }));
  return Boolean(button);
});
await new Promise((r) => setTimeout(r, 350));
const checkoutVisible = await page.evaluate(() =>
  (document.querySelector('#modal-box')?.textContent ?? '').includes('确认订单与支付'),
);
check('计费页打开收银台', checkoutOpened && checkoutVisible);
const paid = await page.evaluate(() => {
  const button = Array.from(document.querySelectorAll('#modal-box button')).find((b) =>
    /确认支付|立即支付|支付/.test(b.textContent ?? ''),
  );
  button?.dispatchEvent(new MouseEvent('click', { bubbles: true }));
  return Boolean(button);
});
await new Promise((r) => setTimeout(r, 1400));
const orderCount = await page.evaluate(() =>
  (document.querySelector('#main-content')?.textContent ?? '').match(/ORD-\d{8}-\d{4}/g)?.length ?? 0,
);
check('收银台支付生成订单', paid && orderCount > 3, `订单数 ${orderCount}`);

// 13. responsive dock
await page.setViewport({ width: 390, height: 844 });
await page.evaluate(() => window.__shot({ nav: 'files', theme: 'light' }));
await new Promise((r) => setTimeout(r, 300));
const dockVisible = await page.evaluate(() => {
  const dock = document.querySelector('#mobile-bottom-nav');
  return dock ? getComputedStyle(dock).display !== 'none' : false;
});
check('390 宽移动端 dock 可见', dockVisible);

check('无 JS 运行时错误', errors.length === 0, errors.slice(0, 3).join(' | '));

await browser.close();
const failed = results.filter((r) => !r.ok);
console.log(`\n${results.length - failed.length}/${results.length} checks passed`);
process.exit(failed.length === 0 ? 0 : 1);
