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
  await page.getByRole('link', { name: 'View all records', exact: true }).click();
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

test('a released balance and order history both open the same private return without offering another payment', async ({ page }) => {
  await mockAccount(page);
  await page.addInitScript(() => localStorage.setItem('dexwallet:user:language', 'zh-CN'));
  const shareToken = 'c'.repeat(32), releasedAt = '2026-12-30T07:00:00Z';
  const businessIdx = '02222222222222222', principalIdx = '03333333333333333';
  const record = { businessType: 'combined_return', businessIdx, merchantOrderToken: shareToken,
    amountUsd: '10.00', status: 'processing', createdAt: releasedAt };
  const entry = { businessType: 'combined_base_principal', action: 'release', kind: 'usd_balance', activity: 'released',
    idx: 'entry', voucherIdx: 'voucher', businessIdx: principalIdx, amount: '3.00', balanceAfter: '7.80',
    balancePart: 'available', direction: 'in', unit: 'USD', merchantOrderToken: shareToken, createdAt: releasedAt };
  await page.route('**/api/v1/user/account-entries*', route => route.fulfill({ json: envelope({ entries: [entry], nextCursor: '' }) }));
  await page.route(routePattern, route => route.fulfill({ json: envelope({ items: [record], nextCursor: '' }) }));
  let state: 'partial' | 'unavailable' | 'completed' = 'partial';
  await page.route('**/api/v1/user/merchant-checkout', route => {
    expect(route.request().postDataJSON()).toEqual({ code: shareToken });
    const progress = { releasedUsd: '3.00', releasedAt, pendingCount: 1, returnedCount: 1 };
    if (state === 'unavailable') return route.fulfill({ status: 503, json: { code: 'SERVICE_UNAVAILABLE', message: 'unavailable', traceId: 'error' } });
    if (state === 'completed') Object.assign(progress, { pendingCount: 0, returnedCount: 2 });
    return route.fulfill({ json: envelope({ shareToken, idx: '04444444444444444', amountUsd: '10.00', methods: ['balance', 'combined'],
      title: '咖啡豆订单', merchantName: '示例商店', state: 'open', balancePaymentAvailable: true,
      combinedReturns: [progress] }) });
  });
  await page.goto(`${base}/#${telegramLaunch()}`);
  await page.waitForURL('**/#/wallet');
  await page.getByRole('link', { name: '查看全部记录', exact: true }).click();
  await page.getByRole('link', { name: '业务订单', exact: true }).click();
  const detail = `${base}/#/checkout/${shareToken}?view=returns`;
  const unintended: string[] = [];
  page.on('request', r => {
    if (r.url().includes('/v1/user/merchant-checkout/') || r.url().includes('/business-records?scope=chain') ||
        r.url().includes('/transfer-policy') || (r.method() === 'POST' && !r.url().endsWith('/merchant-checkout'))) unintended.push(r.url());
  });
  await page.getByRole('link', { name: businessIdx }).click();
  await expect(page).toHaveURL(detail);
  await expect(page.getByText('部分已退，其余处理中')).toBeVisible();
  await expect(page.getByText('已释放美元本金')).toHaveCount(1);
  await expect(page.getByText('3.00 USD', { exact: true })).toBeVisible();
  await expect(page.getByText('原订单状态 · 待付款')).toBeVisible();
  await expect(page.getByRole('button')).toHaveCount(1);
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  await page.screenshot({ path: `test-results/return-progress-${test.info().project.name}.png`, fullPage: true });
  state = 'unavailable';
  await button(page, '查询订单状态').click();
  await expect(page.getByRole('alert')).toBeVisible();
  await expect(page.getByText('链上款项已全部退回')).toHaveCount(0);
  state = 'completed';
  await button(page, '查询订单状态').click();
  await expect(page.getByText('链上款项已全部退回')).toBeVisible();
  await page.getByRole('link', { name: '返回', exact: true }).click();
  await expect(page).toHaveURL(base + '/#/records?view=orders');
  await page.getByRole('link', { name: '账户流水', exact: true }).click();
  await page.getByRole('link', { name: principalIdx }).click();
  await expect(page).toHaveURL(detail);
  await page.getByRole('link', { name: '在 App 查看逐笔退款详情' }).click();
  await expect(page).toHaveURL(base + '/#/download-app');
  await page.getByRole('link', { name: '返回', exact: true }).click();
  await expect(page).toHaveURL(detail);
  await expect(page.getByText('链上款项已全部退回')).toBeVisible();
  expect(unintended).toEqual([]);
});
