import { test, expect } from '@playwright/test';
import { envelope, mockAccount, seedSession, telegramLaunch } from './auth-fixture';

const base = 'http://127.0.0.1:5173';
const account = { kind: 'usd_balance', unit: 'USD', balance: '0.00', heldBalance: '0.00', totalBalance: '0.00' };
const other = [
  { ...account, kind: 'reward_usd', balance: '6.78', totalBalance: '6.78' },
  { ...account, kind: 'task_points', unit: 'POINT', balance: '2312', heldBalance: '0', totalBalance: '2312' },
];
const incoming = { idx: 'entry-1', voucherIdx: '1', businessIdx: '01123456789123456', businessType: 'transfer',
  action: 'post', balancePart: 'available', activity: 'posted', kind: 'usd_balance', unit: 'USD', direction: 'in',
  amount: '30.00', balanceAfter: '268.30', createdAt: '2026-12-30T06:10:00Z' };
const outgoing = { ...incoming, idx: 'entry-2', voucherIdx: '2', businessIdx: '01123456789123457', direction: 'out',
  amount: '8.00', balanceAfter: '238.30', createdAt: '2026-12-29T11:08:00Z' };
const pending = { idx: 'hold-1', businessType: 'withdrawal', businessIdx: '01123456789123458', amount: '12.00',
  unit: 'USD', status: 'held', reason: '', holdVoucherIdx: 'voucher', resolvedVoucherIdx: '',
  createdAt: '2026-12-29T10:10:00Z', resolvedAt: '' };
const unavailable = { status: 503, json: { code: 'SERVICE_UNAVAILABLE', message: 'outage', traceId: 'test' } };
test.use({ viewport: { width: 390, height: 844 }, hasTouch: true });

test('USD balance, holds and recent activity recover independently and a real zero is distinct from unknown', async ({ page }) => {
  await mockAccount(page);
  await seedSession(page);
  let balances = 0, statements = 0, holds = 0;
  let unavailableBalance = true;
  let entryState: 'ok' | 'unavailable' | 'empty' = 'ok';
  await page.route('**/api/v1/user/accounts', route => {
    balances++;
    return route.fulfill(unavailableBalance ? unavailable : { json: envelope({ accounts: [account, ...other] }) });
  });
  await page.route('**/api/v1/user/account-entries?*', route => {
    expect(new URL(route.request().url()).searchParams.get('kind')).toBe('usd_balance');
    statements++;
    return route.fulfill(entryState === 'unavailable' ? unavailable :
      { json: envelope({ entries: entryState === 'ok' ? [incoming] : [], nextCursor: '' }) });
  });
  await page.route('**/api/v1/user/account-holds?*', route => {
    holds++;
    return route.fulfill({ json: envelope({ holds: [], nextCursor: '' }) });
  });
  await page.goto(base + '/#/balance');
  const summary = page.getByRole('region', { name: 'USD balance' });
  await expect(summary.getByRole('alert')).toBeVisible();
  await expect(summary).not.toContainText('0.00 USD');
  await expect(summary).toContainText('—');
  await expect(page.getByRole('article')).toContainText('+30.00 USD');
  const initial = { statements, holds };
  unavailableBalance = false;
  await summary.getByRole('button', { name: 'Try again' }).tap();
  await expect(summary).toContainText('0.00 USD');
  await expect(summary).not.toContainText('6.78');
  await expect(page.getByText('Reserved funds', { exact: true })).toHaveCount(0);
  expect(statements).toBe(initial.statements);
  const balanceReads = balances;
  entryState = 'unavailable';
  await page.getByRole('button', { name: 'Refresh records' }).tap();
  await expect(page.getByRole('alert')).toBeVisible();
  await expect(summary).toContainText('0.00 USD');
  const all = page.getByRole('link', { name: 'View all', exact: true });
  await expect(all).toHaveCount(0);
  entryState = 'empty';
  await page.getByRole('button', { name: 'Try again', exact: true }).tap();
  await expect(page.getByText('No account changes yet.')).toBeVisible();
  await expect(all).toHaveCount(0);
  expect([balances, holds]).toEqual([balanceReads, initial.holds]);
  await page.screenshot({ path: `test-results/usd-empty-${test.info().project.name}.png` });
});

test('USD detail explains only actual reservations and preserves the chosen direction through the Mini App prompts', async ({ page }) => {
  await mockAccount(page);
  await seedSession(page);
  await page.addInitScript(() => localStorage.setItem('dexwallet:user:language', 'zh-CN'));
  await page.route('**/api/v1/user/accounts', route => route.fulfill({ json: envelope({ accounts: [
    { ...account, balance: '268.30', heldBalance: '12.00', totalBalance: '280.30' }, ...other,
  ] }) }));
  await page.route('**/api/v1/user/account-holds?*', route => {
    expect(new URL(route.request().url()).searchParams.get('status')).toBe('held');
    return route.fulfill({ json: envelope({ holds: [pending], nextCursor: '' }) });
  });
  const reserved = { ...outgoing, idx: 'entry-3', businessType: 'withdrawal', activity: 'held',
    businessIdx: pending.businessIdx, amount: pending.amount, createdAt: pending.createdAt };
  await page.route('**/api/v1/user/account-entries?*', route => route.fulfill({
    json: envelope({ entries: [incoming, outgoing, reserved], nextCursor: 'older' }),
  }));
  await page.goto(base + '/#' + telegramLaunch());
  await page.waitForURL('**/#/wallet');
  await page.getByRole('link', { name: '美元余额', exact: true }).tap();
  const url = base + '/#/balance?kind=usd_balance';
  await expect(page).toHaveURL(url);
  const summary = page.getByRole('region', { name: '美元余额' });
  await expect(summary).toContainText('268.30 USD');
  await expect(summary).not.toContainText('280.30 USD');
  const hold = summary.getByRole('button', { name: /占用中.*12.00 USD/ });
  await expect(hold).toBeVisible();
  await expect(page.getByRole('article')).toHaveCount(3);
  await page.screenshot({ path: `test-results/usd-zh-${test.info().project.name}.png` });
  const length = await page.evaluate(() => history.length);
  const writes: string[] = [];
  page.on('request', request => { if (request.method() !== 'GET') writes.push(request.url()); });
  await hold.tap();
  await expect(summary.getByRole('link', { name: pending.businessIdx })).toHaveAttribute('href', '#/withdrawals/' + pending.businessIdx);
  await expect(summary.getByRole('time')).toHaveAttribute('datetime', pending.createdAt);
  await expect(summary).toContainText('尚未扣款');
  await hold.tap();
  await expect(hold).toHaveAttribute('aria-expanded', 'false');
  await page.getByRole('button', { name: '收入', exact: true }).tap();
  await expect(page.getByRole('article')).toHaveCount(1);
  await expect(page.getByRole('article')).toContainText('+30.00 USD');
  await page.getByRole('button', { name: '支出', exact: true }).tap();
  await expect(page.getByRole('article')).toContainText('−8.00 USD');
  await expect(page).toHaveURL(url + '&direction=out');
  for (const name of ['充值', '提现']) {
    await summary.getByRole('button', { name, exact: true }).tap();
    const dialog = page.getByRole('dialog');
    await expect(dialog).toContainText(name);
    await dialog.getByRole('button', { name: '知道了' }).tap();
    await expect(dialog).toHaveCount(0);
    await expect(page.getByRole('button', { name: '支出', exact: true })).toHaveAttribute('aria-pressed', 'true');
  }
  expect(await page.evaluate(() => history.length)).toBe(length);
  await page.getByRole('link', { name: '查看全部', exact: true }).tap();
  await expect(page).toHaveURL(base + '/#/records?kind=usd_balance&direction=out');
  await page.getByRole('link', { name: '返回', exact: true }).tap();
  await expect(page).toHaveURL(url + '&direction=out');
  await expect(page.getByRole('article')).toContainText('−8.00 USD');
  await page.setViewportSize({ width: 320, height: 568 });
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  expect(writes).toEqual([]);
});

test('a mismatched reservation never appears as active and a manual balance refresh clears settled holds', async ({ page }) => {
  await mockAccount(page);
  await seedSession(page);
  let status: 'released' | 'held' | 'none' = 'released';
  await page.route('**/api/v1/user/account-holds?*', route => {
    const released = { ...pending, status: 'released', reason: 'rejected', resolvedVoucherIdx: '2', resolvedAt: incoming.createdAt };
    return route.fulfill({ json: envelope({ holds: status === 'none' ? [] : [status === 'held' ? pending : released], nextCursor: '' }) });
  });
  await page.goto(base + '/#/balance');
  const summary = page.getByRole('region', { name: 'USD balance' });
  await expect(summary.getByRole('alert')).toBeVisible();
  await expect(summary).not.toContainText('12.00 USD');
  status = 'held';
  await summary.getByRole('button', { name: 'Try again' }).click();
  await expect(summary.getByRole('button', { name: /Reserved.*12.00 USD/ })).toBeVisible();
  status = 'none';
  const finished = page.waitForResponse(response => response.url().includes('/account-holds?'));
  await summary.getByRole('button', { name: 'Refresh balances' }).click();
  await finished;
  await expect(summary).not.toContainText('12.00 USD');
  await expect(summary.getByRole('link', { name: 'View reserved funds' })).toHaveCount(0);
});
