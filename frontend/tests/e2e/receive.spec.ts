import { readFile } from 'node:fs/promises';
import { expect, test, type Page } from '@playwright/test';
import { envelope, mockAccount, seedSession, telegramLaunch, userIdx } from './auth-fixture';

const base = 'http://127.0.0.1:5173/#';
const personal = {
  user: { idx: userIdx, nickname: 'Alice', avatarUrl: '' }, code: 'sample-code',
  url: 'https://wallet.example/#/pay?code=sample-code', telegramUrl: 'https://t.me/example_bot/app?startapp=sample-code',
};
const api = '**/api/v1/user/receive-code';

async function scan(page: Page, png: string) {
  await page.addScriptTag({ path: 'apps/user/node_modules/@zxing/browser/umd/zxing-browser.min.js' });
  return page.evaluate(async src => {
    const { BrowserQRCodeReader } = Reflect.get(window, 'ZXingBrowser');
    const result = await new BrowserQRCodeReader().decodeFromImageUrl(src);
    return result.getText();
  }, png);
}

test.use({ viewport: { width: 390, height: 844 } });
test.beforeEach(async ({ page }) => {
  await mockAccount(page);
  await seedSession(page);
});

test('withholds QR and actions while pending or mismatched, retries and offers manual copy', async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 640 });
  let release!: () => void;
  const pending = new Promise<void>(done => { release = done; });
  let response = { ...personal, user: { ...personal.user, idx: '09876543210987654' } };
  await page.route(api, async route => {
    await pending;
    await route.fulfill({ json: envelope(response) });
  });
  await page.addInitScript(() => Object.defineProperty(navigator, 'clipboard', { value: undefined }));
  await page.goto(base + '/receive');
  await expect(page.getByRole('tab', { name: 'Receive on chain' })).toBeEnabled();
  for (const name of ['Copy link', 'Save', 'Share']) await expect(page.getByRole('button', { name })).toBeDisabled();
  release();
  await expect(page.getByRole('alert')).toContainText('Unable to load');
  await expect(page.getByRole('img')).toHaveCount(0);
  response = { ...personal, url: personal.url + '&amount=1' };
  await page.getByRole('button', { name: 'Try again' }).click();
  await expect(page.getByRole('alert')).toContainText('Unable to load');
  await expect(page.getByRole('button', { name: 'Share' })).toBeDisabled();
  response = { ...personal, user: { ...personal.user, nickname: 'Alice'.repeat(6) } };
  await page.getByRole('button', { name: 'Try again' }).click();
  await expect(page.getByText(userIdx)).toBeVisible();
  await page.getByRole('button', { name: 'Copy link' }).click();
  await expect(page.getByLabel('Select and copy manually')).toHaveValue(personal.url);
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
});

test('browser saves a scannable card and shares the same recipient only after preview', async ({ page }) => {
  await page.route(api, route => route.fulfill({ json: envelope(personal) }));
  const shares: unknown[] = [];
  await page.exposeFunction('reportShare', (value: unknown) => shares.push(value));
  await page.addInitScript(() => {
    localStorage.setItem('dexwallet:user:language', 'zh-CN');
    Object.defineProperties(navigator, {
      canShare: { value: () => true },
      share: { value: ({ files, url, text }: ShareData) => Reflect.get(window, 'reportShare')({ url, text, type: files?.[0]?.type }) },
    });
  });
  await page.goto(base + '/receive');
  await expect(page.getByText(personal.user.nickname)).toBeVisible();
  await page.screenshot({ path: 'test-results/receive-zh-' + test.info().project.name + '.png' });
  const downloading = page.waitForEvent('download');
  await page.getByRole('button', { name: '保存' }).click();
  const download = await downloading;
  expect(download.suggestedFilename()).toBe('DexWallet-QR.png');
  const png = 'data:image/png;base64,' + (await readFile(await download.path())).toString('base64');
  expect(await scan(page, png)).toBe(personal.url);
  await page.getByRole('button', { name: '分享' }).click();
  const preview = page.getByRole('dialog');
  expect(await preview.getByRole('img').getAttribute('src')).toBe(png);
  await preview.getByRole('button', { name: '取消' }).click();
  expect(shares).toEqual([]);
  await page.getByRole('button', { name: '分享' }).click();
  await preview.getByRole('button', { name: '分享' }).click();
  await expect(preview).toHaveCount(0);
  expect(shares).toEqual([{ url: personal.url, text: expect.stringContaining(userIdx), type: 'image/png' }]);
});

test('Mini App uses the configured Telegram code for QR, clipboard and share sheet', async ({ page }) => {
  await page.route(api, route => route.fulfill({ json: envelope(personal) }));
  await page.goto(base + telegramLaunch());
  await page.waitForURL('**/#/wallet');
  const copied: string[] = [], shares: string[] = [];
  await page.exposeFunction('copyText', (text: string) => copied.push(text));
  await page.exposeFunction('eventFromHost', (name: string, payload: string) => {
    if (name === 'web_app_open_tg_link') shares.push(JSON.parse(payload).path_full);
  });
  await page.evaluate(() => {
    Object.defineProperty(navigator, 'clipboard', { value: { writeText: Reflect.get(window, 'copyText') } });
    Object.defineProperty(navigator, 'canShare', { value: () => false });
    Object.assign(window, { TelegramWebviewProxy: { postEvent: Reflect.get(window, 'eventFromHost') } });
    location.hash = '/receive';
  });
  const qr = page.getByRole('img', { name: 'Personal receive QR code' });
  expect(await scan(page, (await qr.getAttribute('src'))!)).toBe(personal.telegramUrl);
  await page.getByRole('button', { name: 'Copy link' }).click();
  await expect(page.getByText('Copied')).toBeVisible();
  expect(copied).toEqual([personal.telegramUrl]);
  const preview = page.getByRole('dialog');
  await page.getByRole('button', { name: 'Save' }).click();
  await expect(preview).toContainText('Press and hold');
  await preview.getByRole('button', { name: 'Cancel' }).click();
  await page.getByRole('button', { name: 'Share' }).click();
  expect(shares).toEqual([]);
  await preview.getByRole('button', { name: 'Share' }).click();
  await expect.poll(() => shares.length).toBe(1);
  const target = new URL(shares[0]!, 'https://t.me');
  expect(target.pathname).toBe('/share/url');
  expect(target.searchParams.get('url')).toBe(personal.telegramUrl);
  expect(target.searchParams.get('text')).toContain(userIdx);
});

test('Back closes the QR preview or support before leaving the receive page', async ({ page }) => {
  await page.route(api, route => route.fulfill({ json: envelope(personal) }));
  await page.goto(base + '/balance');
  await page.getByRole('link', { name: 'Receive', exact: true }).click();
  const qr = page.getByRole('img', { name: 'Personal receive QR code' });
  await expect(qr).toBeVisible();
  for (const name of ['Share', 'Support']) {
    await page.getByRole('button', { name, exact: true }).click();
    await expect(page.getByRole('dialog')).toBeVisible();
    await page.goBack();
    await expect(page.getByRole('dialog')).toHaveCount(0);
    await expect(qr).toBeVisible();
  }
  await page.goBack();
  await expect(page).toHaveURL(base + '/balance');
});

test('failed export leaves the code usable and income history leads back to the balance entry', async ({ page }) => {
  await page.route(api, route => route.fulfill({ json: envelope(personal) }));
  await page.goto(base + '/balance');
  await page.getByRole('link', { name: 'Receive', exact: true }).click();
  const qr = page.getByRole('img', { name: 'Personal receive QR code' });
  await expect(qr).toBeVisible();
  const original = await qr.getAttribute('src');
  await page.evaluate(() => {
    const encode = HTMLCanvasElement.prototype.toDataURL;
    HTMLCanvasElement.prototype.toDataURL = () => {
      HTMLCanvasElement.prototype.toDataURL = encode;
      throw new DOMException('denied', 'SecurityError');
    };
  });
  await page.getByRole('button', { name: 'Save' }).click();
  const failure = page.getByRole('dialog');
  await expect(failure).toContainText('Unable to save');
  await failure.getByRole('button', { name: 'Got it' }).click();
  expect(await qr.getAttribute('src')).toBe(original);
  for (const name of ['Copy link', 'Share']) await expect(page.getByRole('button', { name })).toBeEnabled();
  await page.getByRole('button', { name: 'Share' }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Cancel' }).click();
  await page.getByRole('link', { name: 'View incoming payments' }).click();
  await expect(page).toHaveURL(/direction=in/);
  await page.getByRole('link', { name: 'Back', exact: true }).click();
  await expect(page).toHaveURL(base + '/receive');
  await page.getByRole('link', { name: 'Back', exact: true }).click();
  await expect(page).toHaveURL(base + '/balance');
});
