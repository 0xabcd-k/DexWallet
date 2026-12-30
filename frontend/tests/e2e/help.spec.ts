import { test, expect } from '@playwright/test';
import { mockAccount, seedSession, telegramLaunch } from './auth-fixture';
import { supportContacts } from '../../apps/user/support';

const base = 'http://127.0.0.1:5173';
const contacts = supportContacts({
  DEXWALLET_APP_SUPPORT_EMAIL: process.env.DEXWALLET_APP_SUPPORT_EMAIL ?? '',
  DEXWALLET_APP_SUPPORT_TELEGRAM: process.env.DEXWALLET_APP_SUPPORT_TELEGRAM ?? '',
});
test.use({ viewport: { width: 360, height: 800 } });

test('help is public, survives an account outage and returns to the same identity request', async ({ page }) => {
  const source = `${base}/#/settings?required=telegram&returnTo=%2Ftasks`;
  await page.goto(source);
  const help = page.getByRole('link', { name: /Help and feedback/ });
  await help.click();
  await expect(page.getByRole('heading', { name: 'Help and feedback' })).toBeVisible();
  await page.getByText('Did my payment go through?').click();
  await expect(page.getByText(/Check Orders for the current status/)).toBeVisible();
  await expect(page.getByRole('link', { name: 'Orders' })).toHaveCount(0);
  await page.getByRole('link', { name: 'Back', exact: true }).click();
  await expect(page).toHaveURL(source);

  (await mockAccount(page)).unavailable = true;
  await seedSession(page);
  await page.reload();
  await expect(page.getByRole('alert')).toContainText('temporarily unavailable');
  await help.click();
  await expect(page.getByRole('heading', { name: 'Contact support' })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Copy draft' })).toBeDisabled();
  await page.getByRole('textbox').fill('Cannot load the account');
  await page.getByRole('link', { name: 'Back', exact: true }).click();
  await expect(page).toHaveURL(source);
  await help.click();
  await expect(page.getByRole('textbox')).toHaveValue('');
});

test('Mini App shows only configured contacts and copies a private draft without submitting a request', async ({ page }) => {
  await mockAccount(page);
  const copies: string[] = [];
  const events: unknown[] = [];
  await page.exposeFunction('writeClipboard', (text: string) => copies.push(text));
  await page.exposeFunction('recordEvent', (name: string, payload: string) => events.push([name, JSON.parse(payload)]));
  await page.goto(`${base}/#${telegramLaunch()}`);
  await page.getByRole('link', { name: 'Settings', exact: true }).click();
  await expect(page.getByText('Telegram ID · 7')).toBeVisible();
  await page.getByRole('combobox').selectOption('zh-CN');
  const writes: string[] = [];
  page.on('request', r => { if (r.method() !== 'GET') writes.push(r.url()); });
  await page.evaluate(() => {
    Object.defineProperty(navigator, 'clipboard', { value: { writeText: Reflect.get(window, 'writeClipboard') } });
    Object.assign(window, { TelegramWebviewProxy: { postEvent: Reflect.get(window, 'recordEvent') } });
  });
  await page.getByRole('link', { name: /帮助与反馈/ }).click();
  await page.getByText('在哪里查看钱包和链上付款？').click();
  await page.getByRole('button', { name: '请在 App 中操作' }).click();
  await page.getByRole('dialog').getByRole('button', { name: '知道了' }).click();
  await expect(page.getByRole('dialog')).toHaveCount(0);
  await expect(page.locator('a[href*="wallet-connections"]')).toHaveCount(0);
  await page.getByText('在哪里查看钱包和链上付款？').click();
  await page.getByText('付款后不知道是否成功，怎么办？').click();
  await expect(page.getByRole('link', { name: '业务订单' })).toHaveAttribute('href', '#/records?view=orders');
  await expect(page.getByRole('link', { name: '记录', exact: true })).toHaveAttribute('href', '#/records');
  await expect(page.getByText(/暂未开放反馈渠道/)).toHaveCount(contacts.email || contacts.telegram ? 0 : 1);
  await expect(page.locator('a[href^="mailto:"]')).toHaveCount(contacts.email ? 1 : 0);
  await expect(page.locator('a[href^="https://t.me/"]')).toHaveCount(contacts.telegram ? 1 : 0);
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  await page.screenshot({ path: `test-results/help-zh-${test.info().project.name}.png`, fullPage: true });

  const draft = '转账后页面一直显示处理中';
  await page.getByLabel('反馈草稿').fill(draft);
  await page.getByRole('button', { name: '复制草稿' }).click();
  await expect(page.getByRole('status')).toHaveText('已复制');
  expect(copies).toEqual([draft]);
  expect(await page.evaluate(() => JSON.stringify([localStorage, sessionStorage, history.state, location.href]))).not.toContain(draft);
  expect(events).toEqual([]);
  if (contacts.email) await expect(page.locator('a[href^="mailto:"]')).toHaveAttribute('href', 'mailto:' + contacts.email);
  if (contacts.telegram) {
    const link = page.locator('a[href^="https://t.me/"]');
    await expect(link).toHaveAttribute('href', 'https://t.me/' + contacts.telegram);
    await page.context().route('https://t.me/**', route => route.abort());
    await link.click();
    await expect.poll(() => events).toEqual([['web_app_open_tg_link', { path_full: '/' + contacts.telegram }]]);
  }
  await page.getByRole('link', { name: '返回', exact: true }).click();
  await expect(page).toHaveURL(base + '/#/settings');
  await page.getByRole('link', { name: '返回', exact: true }).click();
  await expect(page).toHaveURL(base + '/#/wallet');
  expect(writes).toEqual([]);
});
