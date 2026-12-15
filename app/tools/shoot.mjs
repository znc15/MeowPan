import puppeteer from 'puppeteer-core';
import { mkdir } from 'node:fs/promises';

const CHROME = 'C:/Program Files/Google/Chrome/Application/chrome.exe';
const argTarget = process.argv.find((arg) => arg.startsWith('--target='))?.slice('--target='.length);
const TARGET = argTarget ?? process.env.SHOT_TARGET ?? 'prototype';
const URL =
  TARGET === 'prototype'
    ? 'file:///C:/Users/littl/Downloads/cloudvault_material_design_3.html'
    : 'http://localhost:5183/';
const OUT = TARGET === 'prototype' ? 'K:/MeowPan/reference-shots' : 'K:/MeowPan/app-shots';

const DESKTOP = { width: 1440, height: 900 };
const TABLET = { width: 768, height: 1024 };
const PHONE = { width: 390, height: 844 };

const SCENARIOS = [
  { name: 'files-grid', nav: 'files', viewMode: 'grid' },
  { name: 'files-list', nav: 'files', viewMode: 'list' },
  { name: 'files-folder', nav: 'files', folder: 'f-dir-1', viewMode: 'grid' },
  { name: 'images', nav: 'images' },
  { name: 'docs', nav: 'docs' },
  { name: 'media', nav: 'media' },
  { name: 'shares', nav: 'shares' },
  { name: 'tasks', nav: 'tasks' },
  { name: 'trash', nav: 'trash' },
  { name: 'settings-account', nav: 'settings', settingsTab: 'account' },
  { name: 'settings-notifications', nav: 'settings', settingsTab: 'notifications' },
  { name: 'settings-policies', nav: 'settings', settingsTab: 'policies' },
  { name: 'settings-appearance', nav: 'settings', settingsTab: 'appearance' },
  { name: 'profile', nav: 'profile' },
  { name: 'billing', nav: 'billing' },
  { name: 'files-grid-dark', nav: 'files', viewMode: 'grid', theme: 'dark' },
  { name: 'images-dark', nav: 'images', theme: 'dark' },
  { name: 'home', overlay: 'home' },
  { name: 'home-dark', overlay: 'home', theme: 'dark' },
  { name: 'auth', overlay: 'auth' },
  { name: 'auth-register', overlay: 'auth', authMode: 'register' },
  { name: 'download', overlay: 'download' },
  { name: 'apidocs', overlay: 'docs' },
  { name: 'share', overlay: 'share' },
  { name: 'share-unlocked', overlay: 'share', unlock: true },
  { name: 'tablet-files', nav: 'files', viewport: TABLET },
  { name: 'phone-files', nav: 'files', viewport: PHONE },
  { name: 'phone-home', overlay: 'home', viewport: PHONE },
];

function prototypeDriver(cfg) {
  const root = document.documentElement;
  const theme = cfg.theme ?? 'light';
  state.theme = theme;
  applyAppearance();

  closeAllTopOverlays();
  const share = document.getElementById('share-page-overlay');
  if (share) {
    share.classList.add('hidden');
    share.classList.remove('flex');
  }

  if (cfg.nav) {
    state.nav = cfg.nav;
    state.currentFolderId = cfg.folder ?? 'root';
    state.selectedIds.clear();
    renderAll(false);
  }
  if (cfg.viewMode) {
    state.viewMode = cfg.viewMode;
    renderAll(false);
  }
  if (cfg.settingsTab) {
    state.settingsTab = cfg.settingsTab;
    renderAll(false);
  }
  if (cfg.overlay === 'home') openPageOverlay('home');
  if (cfg.overlay === 'download') openPageOverlay('download');
  if (cfg.overlay === 'docs') openPageOverlay('docs');
  if (cfg.overlay === 'auth') openAuthOverlay(cfg.authMode ?? 'login');
  if (cfg.overlay === 'share') {
    openShareLandingPage('sh-1');
    if (cfg.unlock) {
      state.shareUnlockedIds.add('sh-1');
      renderShareLandingBody();
    }
  }
  if (window.lucide) lucide.createIcons();
}

/* The React app exposes a shot hook on window in dev builds. */
async function appDriver(page, scenario) {
  await page.evaluate((cfg) => {
    // eslint-disable-next-line @typescript-eslint/no-explicit-any
    const shot = window.__shot;
    if (typeof shot === 'function') shot(cfg);
  }, scenario);
}

async function main() {
  await mkdir(OUT, { recursive: true });
  const browser = await puppeteer.launch({
    executablePath: CHROME,
    headless: true,
    args: ['--allow-file-access-from-files', '--font-render-hinting=none', '--force-device-scale-factor=1'],
  });
  const onlyArg = process.argv.find((arg) => arg.startsWith('--only='))?.slice('--only='.length);
  const only = (onlyArg ?? process.env.SHOT_ONLY)?.split(',').filter(Boolean);
  const scenarios = only ? SCENARIOS.filter((s) => only.includes(s.name)) : SCENARIOS;

  for (const scenario of scenarios) {
    const page = await browser.newPage();
    page.on('pageerror', (error) => console.log(`[${scenario.name}] pageerror: ${error.message}`));
    page.on('console', (message) => {
      if (message.type() === 'error') console.log(`[${scenario.name}] console: ${message.text()}`);
    });
    const viewport = scenario.viewport ?? DESKTOP;
    await page.setViewport({ ...viewport, deviceScaleFactor: 1 });
    if (TARGET === 'prototype') {
      await page.goto(URL, { waitUntil: 'networkidle2', timeout: 60000 });
      await page.evaluate(prototypeDriver, { ...scenario, theme: scenario.theme ?? 'light', viewport: undefined });
    } else {
      await page.goto(`${URL}#${scenario.name}`, { waitUntil: 'domcontentloaded' });
      await page.waitForFunction(() => document.body.dataset.ready === '1', { timeout: 30000 });
      await appDriver(page, { ...scenario, theme: scenario.theme ?? 'light', viewport: undefined });
    }
    await new Promise((r) => setTimeout(r, 1400));
    await page.screenshot({ path: `${OUT}/${scenario.name}.png` });
    console.log(`shot ${scenario.name} ${viewport.width}x${viewport.height}`);
    await page.close();
  }
  await browser.close();
}

main().catch((error) => {
  console.error(error);
  process.exit(1);
});
