import { readFile, writeFile, readdir } from 'node:fs/promises';
import path from 'node:path';

const REF_DIR = 'K:/MeowPan/reference-shots';
const APP_DIR = 'K:/MeowPan/app-shots';
const OUT_DIR = 'K:/MeowPan/diff';

const CHROME = 'C:/Program Files/Google/Chrome/Application/chrome.exe';

async function main() {
  const { default: puppeteer } = await import('puppeteer-core');
  const browser = await puppeteer.launch({ executablePath: CHROME, headless: true });
  const page = await browser.newPage();
  await page.setContent('<!doctype html><html><body style="margin:0"><canvas id="c"></canvas></body></html>');

  const names = (await readdir(APP_DIR)).filter((f) => f.endsWith('.png')).sort();
  const rows = [];

  for (const name of names) {
    const ref = await readFile(path.join(REF_DIR, name)).catch(() => null);
    if (!ref) {
      rows.push({ name, status: 'no-reference' });
      continue;
    }
    const app = await readFile(path.join(APP_DIR, name));
    const result = await page.evaluate(
      async (a, b) => {
        const load = (src) =>
          new Promise((resolve, reject) => {
            const img = new Image();
            img.onload = () => resolve(img);
            img.onerror = reject;
            img.src = src;
          });
        const [ia, ib] = await Promise.all([load(a), load(b)]);
        const w = Math.min(ia.width, ib.width);
        const h = Math.min(ia.height, ib.height);
        const canvas = document.getElementById('c');
        canvas.width = w;
        canvas.height = h;
        const ctx = canvas.getContext('2d', { willReadFrequently: true });
        ctx.drawImage(ia, 0, 0);
        const da = ctx.getImageData(0, 0, w, h).data;
        ctx.clearRect(0, 0, w, h);
        ctx.drawImage(ib, 0, 0);
        const db = ctx.getImageData(0, 0, w, h).data;
        const out = ctx.createImageData(w, h);
        let changed = 0;
        let total = 0;
        for (let i = 0; i < da.length; i += 4) {
          const d =
            Math.abs(da[i] - db[i]) + Math.abs(da[i + 1] - db[i + 1]) + Math.abs(da[i + 2] - db[i + 2]);
          total += d;
          if (d > 36) {
            changed++;
            out.data[i] = 255;
            out.data[i + 1] = 0;
            out.data[i + 2] = 128;
            out.data[i + 3] = 255;
          } else {
            const gray = 255 - Math.round((da[i] + da[i + 1] + da[i + 2]) / 24);
            out.data[i] = gray;
            out.data[i + 1] = gray;
            out.data[i + 2] = gray;
            out.data[i + 3] = 255;
          }
        }
        ctx.putImageData(out, 0, 0);
        return {
          width: w,
          height: h,
          sizeMismatch: ia.width !== ib.width || ia.height !== ib.height,
          changedPct: (changed / (w * h)) * 100,
          meanDiff: total / (w * h) / 3,
          diff: canvas.toDataURL('image/png'),
        };
      },
      `data:image/png;base64,${ref.toString('base64')}`,
      `data:image/png;base64,${app.toString('base64')}`,
    );
    const base64 = result.diff.split(',')[1];
    await writeFile(path.join(OUT_DIR, name.replace('.png', '-diff.png')), Buffer.from(base64, 'base64'));
    rows.push({
      name,
      status: 'ok',
      changedPct: Number(result.changedPct.toFixed(2)),
      meanDiff: Number(result.meanDiff.toFixed(1)),
      sizeMismatch: result.sizeMismatch,
    });
  }

  await browser.close();
  rows.sort((a, b) => (b.changedPct ?? -1) - (a.changedPct ?? -1));
  for (const row of rows) {
    console.log(
      row.status === 'ok'
        ? `${row.name}: ${row.changedPct}% pixels differ (mean ${row.meanDiff})${row.sizeMismatch ? ' SIZE MISMATCH' : ''}`
        : `${row.name}: ${row.status}`,
    );
  }
}

main().catch((error) => {
  console.error(error);
  process.exit(1);
});
