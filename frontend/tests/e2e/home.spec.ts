import { expect, test, type Page } from '@playwright/test';
import { envelope, mockAccount, seedSession, telegramLaunch } from './auth-fixture';

const base = 'http://127.0.0.1:5173';
test.use({ viewport: { width: 390, height: 844 }, hasTouch: true });

async function signedIn(page: Page) {
  await mockAccount(page);
  await seedSession(page);
  await page.route('**/api/v1/user/accounts', route => route.fulfill({ json: envelope({ accounts: [
    { kind: 'usd_balance', unit: 'USD', balance: '1284.67', heldBalance: '8.99', totalBalance: '1293.66' },
    { kind: 'reward_usd', unit: 'USD', balance: '2.50', heldBalance: '0.00', totalBalance: '2.50' },
    { kind: 'task_points', unit: 'POINT', balance: '100', heldBalance: '0', totalBalance: '100' },
  ] }) }));
  const debit = { idx: '1', voucherIdx: '1', businessIdx: '01234567890123456', businessType: 'transfer', action: 'post',
    balancePart: 'available', activity: 'posted', kind: 'usd_balance', unit: 'USD', direction: 'out', amount: '5.00',
    balanceAfter: '1284.67', createdAt: '2026-12-30T08:00:00Z' };
  await page.route('**/api/v1/user/account-entries?*', route => route.fulfill({ json: envelope({ entries: [
    debit, { ...debit, idx: '2', voucherIdx: '2', businessIdx: '01234567890123455', businessType: 'deposit', direction: 'in',
      amount: '2.50', balanceAfter: '1289.67', createdAt: '2026-12-29T15:00:00Z' },
  ], nextCursor: '' }) }));
}

test('overview masks amounts, opens details separately and returns home without an extra history entry', async ({ page }) => {
  await signedIn(page);
  await page.goto(base + '/#/wallet');
  const home = page.getByRole('link', { name: 'Go to home' });
  await expect(page.getByRole('navigation').getByRole('link')).toHaveCount(1);
  await expect(home).toHaveText('');
  await expect(page.getByRole('region', { name: 'USD balance' })).toContainText('1,284.67 USD');
  await expect(page.getByRole('article').first()).toContainText('−5.00 USD');
  await page.screenshot({ path: `test-results/home-en-${test.info().project.name}.png` });
  await page.getByRole('button', { name: 'Hide amounts' }).tap();
  await expect(page.locator('main')).not.toContainText('1,284.67');
  await expect(page.getByRole('article').first()).not.toContainText('5.00');
  await page.getByRole('link', { name: 'Settings' }).tap();
  await home.tap();
  await expect(page.getByRole('button', { name: 'Show amounts' })).toBeVisible();
  await page.getByRole('button', { name: 'Show amounts' }).tap();
  await expect(page.getByRole('article').first()).toContainText('−5.00 USD');
  await page.getByRole('link', { name: '01234567890123455' }).tap();
  await expect(page).toHaveURL(base + '/#/records?businessIdx=01234567890123455');
  await page.getByRole('link', { name: 'Back', exact: true }).tap();
  await page.setViewportSize({ width: 320, height: 530 });
  await page.evaluate(() => window.scrollTo(0, 600));
  const length = await page.evaluate(() => history.length);
  expect(await page.evaluate(() => scrollY)).toBeGreaterThan(0);
  await home.tap();
  await expect.poll(() => page.evaluate(() => scrollY)).toBe(0);
  expect(await page.evaluate(() => history.length)).toBe(length);
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320);
  await page.getByRole('link', { name: 'View all records' }).tap();
  await expect(page).toHaveURL(base + '/#/records');
  await home.tap();
  await expect(page).toHaveURL(base + '/#/wallet');
  await expect.poll(() => page.evaluate(() => scrollY)).toBe(0);
});

test('Mini App posters switch in place and the download prompt preserves the selected slide', async ({ page }) => {
  await signedIn(page);
  await page.addInitScript(() => localStorage.setItem('dexwallet:user:language', 'zh-CN'));
  await page.goto(base + '/#' + telegramLaunch());
  await page.waitForURL('**/#/wallet');
  const posters = page.getByRole('region', { name: '活动海报' });
  const dots = posters.getByRole('button');
  await expect(dots).toHaveCount(4);
  await expect(dots.first()).toHaveAttribute('aria-current', 'true');
  await expect(page.getByRole('article').first()).toContainText('5.00 USD');
  const before = await page.evaluate(() => history.length);
  const writes: string[] = [];
  page.on('request', request => { if (request.method() !== 'GET') writes.push(request.url()); });
  for (let index = 0; index < 4; index++) {
    await dots.nth(index).tap();
    await expect(dots.nth(index)).toHaveAttribute('aria-current', 'true');
    await page.screenshot({ path: `test-results/home-zh-${index}-${test.info().project.name}.png` });
  }
  await page.getByRole('button', { name: '链上资产' }).tap();
  await expect(page.getByRole('dialog')).toContainText('请在 App 中操作');
  await page.getByRole('button', { name: '知道了' }).tap();
  await expect(page.getByRole('dialog')).toHaveCount(0);
  await expect(dots.last()).toHaveAttribute('aria-current', 'true');
  await expect(page).toHaveURL(base + '/#/wallet');
  expect(await page.evaluate(() => history.length)).toBe(before);
  expect(writes).toEqual([]);
  await page.getByRole('link', { name: '任务', exact: true }).tap();
  await page.getByRole('link', { name: '返回', exact: true }).tap();
  await expect(dots.last()).toHaveAttribute('aria-current', 'true');
  await expect.poll(() => posters.evaluate(node => node.querySelector('[aria-hidden="false"]')?.getBoundingClientRect().left))
    .toBe(await posters.evaluate(node => node.getBoundingClientRect().left));
});
