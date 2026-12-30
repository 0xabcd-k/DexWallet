import { createRequire } from 'node:module';
import { test, expect, type Page } from '@playwright/test';
import { envelope, mockAccount, seedSession } from './auth-fixture';

const requireUser = createRequire(new URL('../../apps/user/package.json', import.meta.url));
const qr: { toDataURL: (text: string, options: { width: number }) => Promise<string> } = requireUser('qrcode');
const url = 'http://127.0.0.1:5173/#/pay';
const alice = '09876543210987654', bob = '01111111111111111';
const account = (idx: string) => ({ idx, nickname: idx === alice ? 'Alice' : 'Bob', avatarUrl: '' });
const link = (idx: string) => 'https://wallet.example/#/pay?code=' + Buffer.from(JSON.stringify([1, 'account', idx, 'fixture'])).toString('base64url');

async function picture(page: Page, ...codes: string[]) {
  const images = await Promise.all(codes.map(text => qr.toDataURL(text, { width: 360 })));
  return page.evaluate(async sources => {
    const canvas = document.createElement('canvas');
    canvas.width = sources.length * 360; canvas.height = 360;
    const ctx = canvas.getContext('2d')!;
    for (const [i, src] of sources.entries()) {
      const image = new Image(); image.src = src; await image.decode();
      ctx.drawImage(image, i * 360, 0);
    }
    return canvas.toDataURL();
  }, images);
}
async function album(page: Page, ...codes: string[]) {
  const photo = await picture(page, ...codes);
  const upload = page.waitForEvent('filechooser');
  await page.getByRole('button', { name: 'Choose from photos' }).click();
  await (await upload).setFiles({ name: 'qr.png', mimeType: 'image/png', buffer: Buffer.from(photo.split(',')[1]!, 'base64') });
}
test.use({ viewport: { width: 390, height: 844 } });
test.beforeEach(async ({ page }) => {
  await mockAccount(page); await seedSession(page);
  await page.route('**/user/transfer-targets/resolve', route => {
    const { recipientIdx, receiveCode } = route.request().postDataJSON();
    const idx = recipientIdx || [alice, bob].find(value => link(value) === receiveCode);
    if (!idx) return route.fulfill({ status: 400, json: { code: 'INVALID_ARGUMENT', traceId: 'fixture', message: 'invalid' } });
    return route.fulfill({ json: envelope(account(idx)) });
  });
});

test('camera denial leaves the album available, unknown content stays local and multiple targets require a choice', async ({ page }) => {
  const sent: string[] = [];
  page.on('request', r => { if (r.url().endsWith('/transfers') || r.url().includes('unknown.invalid')) sent.push(r.url()); });
  await page.addInitScript(() => {
    Object.defineProperty(navigator, 'mediaDevices', { value: {
      getUserMedia: async () => { throw new DOMException('denied', 'NotAllowedError'); },
    } });
  });
  await page.goto(url);
  await expect(page.getByText('Camera access is off')).toBeVisible();
  await page.screenshot({ path: 'test-results/payment-scan-' + test.info().project.name + '.png' });
  await album(page, 'https://unknown.invalid/call');
  await expect(page.getByRole('dialog')).toContainText('Payment code not recognized');
  await page.getByRole('button', { name: 'Scan again' }).click();
  await album(page, link(alice), link(bob), 'https://unknown.invalid/call');
  await expect(page.getByRole('dialog')).toContainText('2 valid payment codes found');
  await expect(page.getByRole('button', { name: 'Confirm payment' })).toHaveCount(0);
  await page.getByRole('button', { name: /Bob/ }).click();
  await expect(page.getByLabel('Recipient ID')).toHaveValue(bob);
  await expect(page.getByLabel('Transfer amount (USD)')).toHaveValue('');
  await expect(page.getByRole('button', { name: 'Continue' })).toBeDisabled();
  await page.getByRole('button', { name: 'Scan again' }).click();
  await album(page, link(alice));
  await expect(page.getByLabel('Recipient ID')).toHaveValue(alice);
  expect(sent).toEqual([]);
});

test('camera stream decodes a real QR and stops after recognition', async ({ page }) => {
  const data = await picture(page, link(bob));
  await page.addInitScript(src => {
    const getUserMedia = async () => {
      const canvas = document.createElement('canvas'); canvas.width = canvas.height = 360;
      const image = new Image(); image.src = src; await image.decode();
      const stream = canvas.captureStream(10);
      const track = stream.getVideoTracks()[0]!;
      Reflect.set(window, 'cameraTrack', track);
      const timer = setInterval(() => {
        if (track.readyState === 'ended') clearInterval(timer);
        else canvas.getContext('2d')!.drawImage(image, 0, 0);
      }, 40);
      return stream;
    };
    Object.defineProperty(navigator, 'mediaDevices', { value: { getUserMedia } });
  }, data);
  await page.goto(url);
  await expect(page.getByLabel('Recipient ID')).toHaveValue(bob);
  await expect.poll(() => page.evaluate(() => Reflect.get(window, 'cameraTrack').readyState)).toBe('ended');
  await expect(page.getByText('Recipient: Bob')).toBeVisible();
});

test('editing the account rejects stale lookups and unavailable accounts, then reviews only the current recipient', async ({ page }) => {
  let release!: () => void;
  const waiting = new Promise<void>(done => { release = done; });
  await page.route('**/user/transfer-targets/resolve', async route => {
    const { recipientIdx } = route.request().postDataJSON();
    if (recipientIdx === alice) await waiting;
    if (recipientIdx === '02222222222222222') return route.fulfill({ status: 400, json: { code: 'TRANSFER_RECIPIENT_UNAVAILABLE', traceId: 'test', message: 'unavailable' } });
    await route.fulfill({ json: envelope(account(recipientIdx)) });
  });
  await page.goto(url);
  await page.getByRole('button', { name: 'Manual entry' }).click();
  const field = page.getByLabel('Recipient ID'), next = page.getByRole('button', { name: 'Continue' });
  await page.getByLabel('Transfer amount (USD)').fill('2.01');
  await expect(next).toBeDisabled();
  const first = page.waitForRequest('**/user/transfer-targets/resolve');
  await field.fill(alice); await first;
  await field.fill('02222222222222222');
  await expect(page.getByRole('alert')).toContainText('Account not found');
  release();
  await expect(next).toBeDisabled();
  await field.fill(bob);
  await expect(page.getByText('Recipient: Bob')).toBeVisible();
  await page.screenshot({ path: 'test-results/payment-manual-' + test.info().project.name + '.png' });
  await next.click();
  await expect(page.locator('.payment-review')).toContainText(bob);
  await expect(page.locator('.payment-review')).not.toContainText(alice);
  await page.goBack();
  await expect(page.locator('.payment-review')).toHaveCount(0);
  await expect(field).toHaveValue(bob);
  await expect(page.getByLabel('Transfer amount (USD)')).toHaveValue('2.01');
});

test('Chinese clipboard preview is explicit and a rejected payment code never enables review', async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 650 });
  await page.addInitScript(value => {
    localStorage.setItem('dexwallet:user:language', 'zh-CN');
    Object.defineProperty(navigator, 'clipboard', { value: { readText: async () => value } });
  }, link(alice));
  await page.goto(url);
  await page.getByRole('button', { name: '粘贴收款信息' }).click();
  const dialog = page.getByRole('dialog');
  await expect(dialog.getByRole('textbox')).toHaveValue(link(alice));
  await dialog.getByRole('textbox').fill('https://wallet.example/#/pay?code=fake');
  await dialog.getByRole('button', { name: '下一步' }).click();
  await expect(page.getByText('无法识别收款码')).toBeVisible();
  await page.getByRole('button', { name: '重新扫码' }).click();
  await dialog.getByRole('textbox').fill(link(bob));
  await dialog.getByRole('button', { name: '下一步' }).click();
  await expect(dialog).toHaveCount(0);
  await expect(page.getByLabel('收款人 idx')).toHaveValue(bob);
  await expect(page.getByRole('button', { name: '下一步' })).toBeDisabled();
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
});
