import { expect, test, type Page } from '@playwright/test';
import { envelope, mockAccount, seedSession, telegramLaunch } from './auth-fixture';

const base = 'http://127.0.0.1:5173';
const routePattern = '**/api/v1/user/business-records?*';
const transfer = {
  businessType: 'transfer', businessIdx: '01111111111111111', createdAt: '2026-12-30T07:00:00Z',
  amountUsd: '9007199254740993.01', status: 'completed', incoming: true,
};
const rejected = {
  businessType: 'reward_transfer', businessIdx: '02222222222222222', createdAt: '2026-12-29T13:31:00Z',
  amountUsd: '8.00', status: 'failed',
};
const button = (page: Page, name: string) => page.getByRole('button', { name, exact: true });
test.use({ viewport: { width: 390, height: 844 } });

test('order history queries full status and exact reference, pages and returns to the same order', async ({ page }) => {
  await mockAccount(page); await seedSession(page);
  let failNext = true, reads = 0;
  await page.route(routePattern, route => {
    reads++;
    expect(route.request().method()).toBe('GET');
    const query = new URL(route.request().url()).searchParams;
    expect(query.get('scope')).toBe('account');
    expect(query.has('kind')).toBe(false);
    const status = query.get('status'), idx = query.get('businessIdx');
    if (query.has('before')) {
      expect(query.get('before')).toBe('first-page');
      if (failNext) {
        failNext = false;
        return route.fulfill({ status: 503, json: { code: 'SERVICE_UNAVAILABLE', message: 'unavailable', traceId: 'error' } });
      }
      return route.fulfill({ json: envelope({ items: [transfer], nextCursor: '' }) });
    }
    return route.fulfill({ json: envelope({
      items: status === 'completed' ? [transfer] : status === 'failed' && idx && idx !== rejected.businessIdx ? [] : [rejected],
      nextCursor: status || idx ? '' : 'first-page',
    }) });
  });
  await page.route('**/api/v1/user/transfers/' + transfer.businessIdx, route => route.fulfill({ json: envelope({
    idx: transfer.businessIdx, amount: transfer.amountUsd, unit: 'USD', direction: 'in', fee: '0.00',
    counterparty: { idx: '03333333333333333', nickname: 'Mia', avatarUrl: '' }, createdAt: transfer.createdAt, status: 'completed',
  }) }));
  await page.goto(base + '/#/records?kind=task_points');
  await page.getByRole('link', { name: 'Orders', exact: true }).click();
  const rows = page.getByRole('article');
  await expect(rows).toContainText('Rejected · Rewards returned');
  await button(page, 'Load more').click();
  await expect(page.getByRole('alert')).toBeVisible();
  await expect(rows).toHaveCount(1);
  await button(page, 'Try again').click();
  await expect(rows).toHaveCount(2);
  await expect(rows.last()).toContainText('9,007,199,254,740,993.01 USD');
  const previous = reads;
  await page.getByRole('link', { name: transfer.businessIdx }).click();
  await expect(page).toHaveURL(`${base}/#/transfers/${transfer.businessIdx}`);
  await expect(rows).toContainText('Mia');
  await page.getByRole('link', { name: 'Back', exact: true }).click();
  await expect(rows).toHaveCount(2);
  expect(reads).toBe(previous);
  await button(page, 'Completed').click();
  await expect(rows).toHaveCount(1);
  await expect(rows).toContainText('Transfer received');
  await button(page, 'Unsuccessful').click();
  await expect(rows).toContainText('Rewards returned');
  const reference = page.getByLabel('Business ID', { exact: true });
  await reference.fill('123');
  await expect(button(page, 'Find order')).toBeDisabled();
  await reference.fill(transfer.businessIdx);
  await button(page, 'Find order').click();
  await expect(page.getByText('No matching orders in this history.')).toBeVisible();
  await button(page, 'Clear filters').click();
  await expect(rows).toHaveCount(1);
  await expect(reference).toHaveValue('');
});

test('Mini App offers guidance for chain history and never reads the App-only endpoint', async ({ page }) => {
  await mockAccount(page);
  const reads: string[] = [];
  await page.route(routePattern, route => {
    reads.push(route.request().url());
    return route.fulfill({ json: envelope({ items: [], nextCursor: '' }) });
  });
  await page.goto(`${base}/#${telegramLaunch()}`);
  await page.waitForURL('**/#/wallet');
  await page.getByRole('link', { name: 'Records', exact: true }).click();
  await page.getByRole('link', { name: 'On-chain in App' }).click();
  await expect(page).toHaveURL(base + '/#/download-app');
  await page.getByRole('link', { name: 'Back', exact: true }).click();
  await expect(page).toHaveURL(base + '/#/records');
  await page.evaluate(() => { location.hash = '/records?view=chain'; });
  await expect(page).toHaveURL(base + '/#/download-app');
  expect(reads).toEqual([]);
});

test('order filters reject stale or mismatched receipts and display Chinese order states on a narrow screen', async ({ page }) => {
  await mockAccount(page); await seedSession(page);
  await page.addInitScript(() => localStorage.setItem('dexwallet:user:language', 'zh-CN'));
  let mismatch = true;
  const pending = { ...rejected, status: 'processing', businessIdx: '04444444444444444' };
  await page.route(routePattern, route => {
    const query = new URL(route.request().url()).searchParams;
    const items = query.get('status') === 'processing' ? [mismatch ? transfer : pending] :
      [pending, { ...transfer, amountUsd: '25.00' }, rejected];
    return route.fulfill({ json: envelope({ items, nextCursor: '' }) });
  });
  await page.goto(base + '/#/records?view=orders');
  await expect(page.getByRole('article')).toHaveCount(3);
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  await page.screenshot({ path: `test-results/business-zh-${test.info().project.name}.png` });
  await button(page, '处理中').click();
  await expect(page.getByRole('alert')).toBeVisible();
  await expect(page.getByRole('article')).toHaveCount(0);
  mismatch = false;
  await button(page, '刷新记录').click();
  await expect(page.getByRole('article')).toContainText(pending.businessIdx);
});
