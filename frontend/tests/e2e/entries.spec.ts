import { test, expect, type Page } from '@playwright/test';
import { envelope, mockAccount, seedSession, telegramLaunch, userIdx } from './auth-fixture';
const base = 'http://127.0.0.1:5173';
const deposit = { idx: 'entry-2', voucherIdx: 'voucher-2', businessIdx: '01234567890123456', businessType: 'deposit', action: 'post', balancePart: 'available', activity: 'posted', kind: 'usd_balance', unit: 'USD', direction: 'in', amount: '9007199254740993.01', balanceAfter: '9007199254740993.01', createdAt: '2026-10-30T08:00:00Z' };
const debit = { ...deposit, idx: 'entry-1', voucherIdx: 'voucher-1', businessType: 'transfer', direction: 'out', amount: '5.00', balanceAfter: '9007199254740988.01' };
const points = { ...deposit, idx: 'points-1', businessType: 'reward', kind: 'task_points', unit: 'POINT', amount: '9007199254740993', balanceAfter: '9007199254740993' };
async function chooseAccount(page: Page, account: string, zh = false) {
  await page.getByRole('button', { name: zh ? '筛选' : 'Filter', exact: true }).click();
  const sheet = page.getByRole('dialog');
  await sheet.getByRole('button', { name: account, exact: true }).click();
  await sheet.getByRole('button', { name: zh ? '应用' : 'Apply', exact: true }).click();
}

test.use({ viewport: { width: 390, height: 844 } });

test('records require sign-in, preserve the requested account and show an honest empty state', async ({ page }) => {
  await mockAccount(page);
  await page.goto(`${base}/#/records?kind=reward_usd`);
  await expect(page.getByText('Sign in to view your account records.')).toBeVisible();
  await page.getByRole('link', { name: 'Sign in', exact: true }).click();
  await page.getByLabel('Email', { exact: true }).fill('Alice@example.com');
  await page.getByRole('button', { name: 'Send code', exact: true }).click();
  await page.getByLabel('Verification code', { exact: true }).fill('123456');
  await page.getByRole('button', { name: 'Sign in', exact: true }).click();
  await expect(page).toHaveURL(`${base}/#/records?kind=reward_usd`);
  await page.getByRole('button', { name: 'Filter', exact: true }).click();
  await expect(page.getByRole('button', { name: 'Withdrawable rewards' })).toHaveAttribute('aria-pressed', 'true');
  await page.keyboard.press('Escape');
  await expect(page.getByRole('dialog')).toHaveCount(0);
  await expect(page.getByText('No account changes yet.')).toBeVisible();
});

test('records paginate, filter, refresh and translate while keeping exact amounts and direction', async ({ page }) => {
  await mockAccount(page); await seedSession(page);
  await page.route('**/api/v1/user/account-entries?*', route => {
    const query = new URL(route.request().url()).searchParams;
    const kind = query.get('kind');
    return route.fulfill({ json: envelope(kind === 'task_points' ? { entries: [points], nextCursor: '' } : kind === 'reward_usd' ? { entries: [], nextCursor: '' } : query.has('before') ? { entries: [debit], nextCursor: '' } : { entries: [deposit], nextCursor: 'entry-2' }) });
  });
  await page.goto(`${base}/#/wallet`);
  await page.getByRole('link', { name: 'USD balance', exact: true }).click();
  await page.getByRole('link', { name: 'View all', exact: true }).click();
  await expect(page).toHaveURL(`${base}/#/records?kind=usd_balance`);
  await expect(page.getByRole('article')).toContainText('+9,007,199,254,740,993.01 USD');
  await page.getByRole('button', { name: 'Load more', exact: true }).click();
  await expect(page.getByRole('article')).toHaveCount(2);
  await expect(page.getByRole('article').last()).toContainText('Out −5.00 USD');
  await page.getByRole('button', { name: 'Refresh records' }).click();
  await expect(page.getByRole('article')).toHaveCount(1);
  await chooseAccount(page, 'Task points');
  await expect(page.getByRole('article')).toContainText('+9,007,199,254,740,993 points');
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
  await page.getByRole('link', { name: 'Settings', exact: true }).click();
  await page.getByRole('combobox').selectOption('zh-CN');
  await page.getByRole('link', { name: '返回', exact: true }).click();
  await expect(page.getByRole('article')).toContainText('增加 +9,007,199,254,740,993 积分');
  await page.screenshot({ path: `test-results/ledger-records-${test.info().project.name}.png`, fullPage: true });
  await chooseAccount(page, '待提现奖励', true);
  await expect(page.getByText('暂无账户变动。')).toBeVisible();
  await expect(page.getByRole('article')).toHaveCount(0);
});

test('failed pages preserve displayed records and retry without duplicates or false empty states', async ({ page }) => {
  await mockAccount(page); await seedSession(page);
  let failure = true; let malformed = true;
  await page.route('**/api/v1/user/account-entries?*', route => {
    if (!new URL(route.request().url()).searchParams.has('before')) return route.fulfill({ json: envelope({ entries: [deposit], nextCursor: 'entry-2' }) });
    if (failure) return route.fulfill({ status: 503, json: { code: 'SERVICE_UNAVAILABLE', message: 'unavailable', traceId: 'test' } });
    return route.fulfill({ json: envelope({ entries: [malformed ? { ...debit, amount: 5 } : debit], nextCursor: '' }) });
  });
  await page.goto(`${base}/#/records`);
  await page.getByRole('button', { name: 'Load more', exact: true }).click();
  await expect(page.getByRole('alert')).toBeVisible();
  await expect(page.getByRole('article')).toHaveCount(1);
  await expect(page.getByText('No account changes yet.')).toHaveCount(0);
  failure = false;
  await page.getByRole('button', { name: 'Try again' }).click();
  await expect(page.getByRole('alert')).toBeVisible();
  await expect(page.getByRole('article')).toHaveCount(1);
  malformed = false;
  await page.getByRole('button', { name: 'Try again' }).click();
  await expect(page.getByRole('article')).toHaveCount(2);
  await expect(page.getByRole('alert')).toHaveCount(0);
});

test('filter changes and sign-out discard late statement responses', async ({ page }) => {
  await mockAccount(page); await seedSession(page);
  let release: () => void = () => {}; const blocked = new Promise<void>(resolve => { release = resolve; });
  let started: () => void = () => {}; const reading = new Promise<void>(resolve => { started = resolve; });
  let releaseSignOut: () => void = () => {};
  await page.route('**/api/v1/user/account-entries?*', async route => {
    if (new URL(route.request().url()).searchParams.get('kind') === 'task_points') return route.fulfill({ json: envelope({ entries: [points], nextCursor: '' }) });
    started(); await blocked;
    await route.fulfill({ json: envelope({ entries: [deposit], nextCursor: '' }) }).catch(() => {});
  });
  try {
    await page.goto(`${base}/#/records`); await reading;
    await chooseAccount(page, 'Task points');
    await expect(page.getByRole('article')).toContainText('points');
    release();
    await expect(page.getByRole('article')).not.toContainText('USD');
    const pendingSignOut = new Promise<void>(resolve => { releaseSignOut = resolve; });
    let startedSignOut: () => void = () => {};
    const readingSignOut = new Promise<void>(resolve => { startedSignOut = resolve; });
    await page.route('**/api/v1/user/account-entries?*', async route => {
      startedSignOut(); await pendingSignOut;
      await route.fulfill({ json: envelope({ entries: [deposit], nextCursor: '' }) }).catch(() => {});
    });
    await chooseAccount(page, 'USD balance');
    await readingSignOut;
    await page.getByRole('link', { name: 'Settings', exact: true }).click();
    await page.getByRole('button', { name: 'Sign out', exact: true }).click();
    await expect(page).toHaveURL(`${base}/#/wallet`);
    await expect(page.getByText('Sign in to view your balances.')).toBeVisible();
    releaseSignOut();
    await page.goto(`${base}/#/records`);
    await expect(page.getByText('Sign in to view your account records.')).toBeVisible();
    await expect(page.getByRole('article')).toHaveCount(0);
  } finally { release(); releaseSignOut(); }
});

test('Telegram displays own and incoming deposit receipts from credited USD entries', async ({ page }) => {
  await mockAccount(page);
  const mint = '2ydN2Tr1FhRmJJcdqATsFCq5Q1t43bfRQD5tKfSxL7d5';
  const self = { ...deposit, idx: 'entry-self', businessIdx: 'b'.repeat(32), action: 'credit_base_eth', depositSource: 'self', depositAssetId: 'base-sepolia:eth' };
  const incoming = { ...deposit, idx: 'entry-3', businessIdx: 'a'.repeat(32), action: 'credit_test_usdt', depositSource: 'from_other',
    depositAssetId: 'solana-devnet:usdt:' + mint, amount: '4.98', balanceAfter: '9007199254740997.99' };
  await page.route('**/api/v1/user/account-entries?*', route => route.fulfill({ json: envelope({entries: [incoming, self, deposit], nextCursor: ''}) }));
  await page.goto(base + '/#' + telegramLaunch());
  await page.waitForURL('**/#/wallet');
  await page.getByRole('link', { name: 'USD balance', exact: true }).click();
  const incomingRow = page.getByRole('article').filter({ hasText: incoming.businessIdx });
  const selfRow = page.getByRole('article').filter({ hasText: self.businessIdx });
  await expect(incomingRow).toBeVisible();
  const detailRequests: string[] = [];
  page.on('request', req => { if (req.url().includes('/api/v1/user/')) detailRequests.push(req.method() + ' ' + new URL(req.url()).pathname); });
  await incomingRow.getByText('Deposit receipt', { exact: true }).click();
  await expect(incomingRow.locator('details')).toContainText('Deposit from another user');
  await expect(incomingRow.locator('details')).toContainText('4.98 USD');
  await expect(incomingRow.locator('details')).toContainText('Solana Devnet · USDT');
  await expect(incomingRow.locator('details')).toContainText(mint);
  await selfRow.getByText('Deposit receipt', { exact: true }).click();
  await expect(selfRow.locator('details')).toContainText('Your own deposit');
  await expect(selfRow.locator('details')).toContainText('Base Sepolia · ETH');
  await expect(selfRow.locator('details')).toContainText('9,007,199,254,740,993.01 USD');
  await expect(page.getByRole('article').filter({ hasText: deposit.businessIdx }).locator('details')).toHaveCount(0);
  expect(detailRequests.filter(r => !r.startsWith('GET ') || /-orders|beneficiary-payments|deposit-quotes/.test(r))).toEqual([]);
});

test('Telegram finds uncredited App deposits and refreshes a settled order into the USD statement', async ({ page }) => {
  await mockAccount(page);
  const own = { quoteIdx: 'a'.repeat(32), orderIdx: 'b'.repeat(32), targetUsd: '12.50', assetId: 'solana-devnet:sol',
    confirmedAt: Date.UTC(2026, 10, 30), state: 'finalized' };
  const older = { ...own, orderIdx: 'c'.repeat(32), quoteIdx: 'c'.repeat(32), assetId: 'base-sepolia:usdc', state: 'review' };
  let settled = false, failOlder = true;
  const requests: string[] = [];
  await page.route('**/api/v1/user/pending-deposits*', route => {
    const before = new URL(route.request().url()).searchParams.get('before');
    if (before && failOlder) {
      failOlder = false;
      return route.fulfill({ status: 503, json: { code: 'SERVICE_UNAVAILABLE', message: 'Unavailable', traceId: 'fixture' } });
    }
    const data = before === own.quoteIdx ? { items: [older] } : settled ? { items: [older] } : { items: [own], nextCursor: own.quoteIdx };
    return route.fulfill({ json: envelope(data) });
  });
  const bill = { ...deposit, businessIdx: own.orderIdx, depositSource: 'self', depositAssetId: own.assetId, amount: '12.50', balanceAfter: '12.50' };
  await page.route('**/api/v1/user/account-entries?*', route => route.fulfill({ json: envelope({ entries: settled ? [bill] : [], nextCursor: '' }) }));
  await page.goto(base + '/#' + telegramLaunch());
  await page.waitForURL('**/#/wallet');
  page.on('request', req => {
    if (req.url().includes('/api/v1/user/')) requests.push(req.method() + ' ' + new URL(req.url()).pathname);
  });
  await page.getByRole('link', { name: 'USD balance', exact: true }).click();
  const section = page.getByRole('region', { name: 'Uncredited deposits' });
  await expect(section).toContainText('Confirmed on-chain, awaiting USD credit');
  await expect(section).toContainText('Solana Devnet · SOL');
  await expect(section).toContainText(own.orderIdx);
  await expect(section).toContainText('12.50 USD');
  await expect(page.getByRole('article').filter({ hasText: own.orderIdx })).toHaveCount(0);

  await section.getByRole('button', { name: 'Next page' }).click();
  await expect(section.getByRole('alert')).toBeVisible();
  await section.getByRole('button', { name: 'Try again' }).click();
  await expect(section).toContainText('Base Sepolia · USDC');
  await expect(section).toContainText('Under review');

  settled = true;
  await section.getByRole('button', { name: 'Refresh status' }).click();
  await expect(section).not.toContainText(own.orderIdx);
  await expect(section.getByRole('button', { name: 'First page' })).toHaveCount(0);
  const receipt = page.getByRole('article').filter({ hasText: own.orderIdx });
  await receipt.getByText('Deposit receipt').click();
  await expect(receipt.locator('details')).toContainText('Your own deposit');
  await expect(receipt.locator('details')).toContainText('12.50 USD');
  expect(requests).toContain('GET /api/v1/user/pending-deposits');
  expect(requests.every(req => req.startsWith('GET ') && !/deposit-quotes|deposit-orders/.test(req))).toBe(true);
});

const recipientIdx = '09876543210987654';
const transfer = { idx: debit.businessIdx, counterparty: { idx: recipientIdx, nickname: 'Mia', avatarUrl: '' },
  amount: '5.00', fee: '0.00', direction: 'out', unit: 'USD', status: 'completed', createdAt: debit.createdAt };

test.describe('Local calendar days', () => {
  test.use({ timezoneId: 'Asia/Shanghai' });
  test('date, direction and draft filters keep pagination and separate reservations from spending', async ({ page }) => {
    await mockAccount(page); await seedSession(page);
    const calls: string[] = [];
    const held = { ...debit, idx: 'held', activity: 'held' };
    const released = { ...debit, idx: 'released', activity: 'released', direction: 'in' };
    const afterMidnight = { ...debit, createdAt: '2026-10-30T16:00:00Z', activity: 'consumed', balancePart: 'held' };
    await page.route('**/api/v1/user/account-entries?*', route => {
      const query = new URL(route.request().url()).searchParams;
      calls.push(query.toString());
      return route.fulfill({ json: envelope(query.has('before') ? { entries: [afterMidnight], nextCursor: '' } :
        { entries: [deposit, held, released], nextCursor: 'entry-next' }) });
    });
    const button = (name: string) => page.getByRole('button', { name, exact: true });
    await page.goto(`${base}/#/records`);
    await expect(page.getByRole('article')).toHaveCount(3);
    calls.length = 0;
    await button('Income').click();
    await expect(page.getByRole('article')).toHaveCount(1);
    await button('Expenses').click();
    await expect(page.getByText(/No matches in loaded records/)).toBeVisible();
    await button('Filter').click();
    await page.getByText('More filters', { exact: true }).click();
    await page.getByLabel('From date').fill('2026-10-31');
    await page.getByLabel('To date').fill('2026-10-30');
    await expect(button('Apply')).toBeDisabled();
    await page.getByLabel('To date').fill('2026-10-31');
    await button('Apply').click();
    await button('Load more').click();
    await expect(page.getByRole('article')).toContainText('Charged −5.00 USD');
    await button('Filter').click();
    await button('Reset').click();
    await button('Cancel').click();
    await expect(page.getByText('2026-10-31 – 2026-10-31')).toBeVisible();
    await button('All').click();
    await expect(page.getByRole('article')).toHaveCount(1);
    await button('Clear filters').click();
    await expect(page.getByRole('article')).toHaveCount(4);
    expect(calls).toEqual(['limit=20&before=entry-next']);
  });
});

test('record history searches by exact ID and activity, distinct from local filters and empty history', async ({ page }) => {
  await mockAccount(page); await seedSession(page);
  const empty = 'f'.repeat(32);
  await page.route('**/api/v1/user/account-entries?*', route => {
    const q = new URL(route.request().url()).searchParams;
    const matched = q.get('businessIdx') === debit.businessIdx && q.get('activity') === 'posted' && q.get('kind') === 'usd_balance';
    return route.fulfill({ json: envelope({ entries: matched ? [debit] : q.has('businessIdx') ? [] : [deposit], nextCursor: '' }) });
  });
  const button = (name: string) => page.getByRole('button', { name, exact: true });
  await page.goto(`${base}/#/records?kind=usd_balance`);
  await button('Filter').click();
  await page.getByText('More filters', { exact: true }).click();
  const input = page.getByLabel('Business ID', { exact: true });
  await input.fill('123');
  await expect(button('Apply')).toBeDisabled();
  await input.fill(' ' + debit.businessIdx + ' ');
  await page.getByLabel('Ledger activity').selectOption('posted');
  await button('Apply').click();
  await expect(page.getByRole('article')).toContainText('Out −5.00 USD');
  await button('Filter').click();
  await input.fill(empty);
  await button('Apply').click();
  await expect(page.getByText(/No matching records/)).toBeVisible();
  await expect(page.getByText('No account changes yet.')).toHaveCount(0);
  await button('Clear filters').first().click();
  await expect(page.getByRole('article')).toContainText('+9,007,199,254,740,993.01 USD');
});

test('original payment lookup keeps an unknown result separate and never submits a payment', async ({ page }) => {
  await mockAccount(page); await seedSession(page);
  const requestKey = 'payment_lookup_0123456';
  const storage = 'dexwallet:user:pending-transfer:dexwallet_test:' + userIdx;
  await page.addInitScript(({ storage, requestKey, recipientIdx }) => {
    localStorage.setItem(storage, JSON.stringify({ requestKey, recipientIdx, amount: '5' }));
    localStorage.setItem(storage + '-other', JSON.stringify({ requestKey: 'another_request_001', recipientIdx, amount: '9' }));
  }, { storage, requestKey, recipientIdx });
  const calls: string[] = [];
  await page.route('**/api/v1/user/transfers/**', route => {
    calls.push(route.request().method() + ' ' + new URL(route.request().url()).pathname);
    if (calls.length === 1) return route.fulfill({ status: 404, json: { code: 'NOT_FOUND', message: 'missing', traceId: 'test' } });
    if (calls.length === 2) return route.fulfill({ status: 503, json: { code: 'SERVICE_UNAVAILABLE', message: 'unavailable', traceId: 'test' } });
    return route.fulfill({ json: envelope(calls.length === 3 ? { ...transfer, amount: '55.00' } : transfer) });
  });
  await page.route('**/api/v1/user/account-entries?*', route => {
    const q = new URL(route.request().url()).searchParams;
    return route.fulfill({ json: envelope({ entries: q.get('businessIdx') === transfer.idx ? [debit] : [], nextCursor: '' }) });
  });
  const writes: string[] = [];
  page.on('request', req => { if (req.method() === 'POST') writes.push(req.url()); });
  await page.goto(`${base}/#/records`);
  const pending = page.getByRole('region', { name: 'Payment awaiting confirmation' });
  await expect(pending).toContainText('5 USD');
  await expect(pending).toContainText(recipientIdx);
  await expect(pending.getByRole('button')).toHaveCount(1);
  for (let attempt = 1; attempt <= 3; attempt++) {
    await pending.getByRole('button', { name: 'Check original payment' }).click();
    await expect(pending.getByRole('status')).toContainText('Still unconfirmed');
    await expect(pending.getByRole('button', { name: 'Check original payment' })).toBeEnabled();
    await expect(pending).toContainText(requestKey);
    await expect(page.getByRole('article')).toHaveCount(0);
    expect(await page.evaluate(key => localStorage.getItem(key), storage)).toContain(requestKey);
  }
  await pending.getByRole('button').click();
  await expect(page.getByRole('article')).toContainText('Out −5.00 USD');
  await expect(pending).toHaveCount(0);
  expect(calls).toEqual(Array(4).fill('GET /api/v1/user/transfers/by-request/' + requestKey));
  expect(writes).toEqual([]);
  expect(await page.evaluate(key => localStorage.getItem(key), storage)).toBeNull();
  expect(await page.evaluate(key => localStorage.getItem(key + '-other'), storage)).toContain('another_request_001');
});

test('recent and paged entries open the original detail and restore the filtered list and scroll', async ({ page }) => {
  await mockAccount(page); await seedSession(page);
  let reads = 0;
  await page.route('**/api/v1/user/account-entries?*', route => {
    const query = new URL(route.request().url()).searchParams;
    if (query.get('limit') === '3') return route.fulfill({ json: envelope({ entries: [debit], nextCursor: 'more' }) });
    reads++;
    return route.fulfill({ json: envelope(query.has('before') ? { entries: [debit], nextCursor: '' } :
      { entries: Array.from({ length: 16 }, (_, i) => ({ ...debit, idx: 'earlier-' + i, businessIdx: '0111111111111111' + i })), nextCursor: 'more' }) });
  });
  await page.route('**/api/v1/user/transfers/' + transfer.idx, route => route.fulfill({ json: envelope(transfer) }));
  const link = (name: string) => page.getByRole('link', { name, exact: true });
  await page.goto(`${base}/#/wallet`);
  await link(transfer.idx).click();
  await expect(page).toHaveURL(`${base}/#/transfers/${transfer.idx}`);
  await expect(page.getByRole('article')).toContainText('Mia');
  await link('Back').click();
  await link('View all records').click();
  await page.getByRole('button', { name: 'Expenses' }).click();
  await page.getByRole('button', { name: 'Load more' }).click();
  // Center the row above the fixed tab bar so the click itself doesn't auto-scroll.
  await link(transfer.idx).evaluate(element => element.scrollIntoView({ block: 'center' }));
  const beforeDetail = reads;
  const scroll = await page.evaluate(() => window.scrollY);
  expect(scroll).toBeGreaterThan(400);
  await link(transfer.idx).click();
  await expect(page).toHaveURL(`${base}/#/transfers/${transfer.idx}`);
  await expect(page.getByRole('article')).toContainText('Mia');
  await link('Back').click();
  await expect(page.getByRole('article')).toHaveCount(17);
  await expect(page.getByRole('button', { name: 'Expenses' })).toHaveAttribute('aria-pressed', 'true');
  await expect.poll(() => page.evaluate(() => window.scrollY)).toBeCloseTo(scroll, 0);
  expect(reads).toBe(beforeDetail);
});

test('receive opens USD income only, return and reset work, and Chinese filters fit on a phone', async ({ page }) => {
  await mockAccount(page); await seedSession(page);
  await page.addInitScript(() => localStorage.setItem('dexwallet:user:language', 'zh-CN'));
  await page.route('**/api/v1/user/receive-code', route => route.fulfill({ json: envelope({ url: 'https://wallet.example/#/pay?code=sample-code', code: 'sample-code', telegramUrl: '', user: { ...transfer.counterparty, idx: userIdx } }) }));
  await page.route('**/api/v1/user/account-entries?*', route => {
    const q = new URL(route.request().url()).searchParams;
    const incoming = { ...debit, counterpartyNickname: 'Mia', idx: 'in', amount: '25.00', balanceAfter: '78.90', businessIdx: recipientIdx, direction: 'in' };
    return route.fulfill({ json: envelope({ entries: q.get('kind') === 'usd_balance' ? [incoming, { ...debit, balanceAfter: '53.90' }] : [points], nextCursor: '' }) });
  });
  await page.goto(`${base}/#/receive`);
  await page.getByRole('link', { name: '查看收款记录' }).click();
  await expect(page.getByRole('article')).toContainText('+25.00 USD');
  await expect(page.getByRole('article')).toContainText('来自 Mia 的转账');
  await page.getByRole('button', { name: '筛选', exact: true }).click();
  await page.getByRole('button', { name: '任务积分', exact: true }).click();
  await page.goBack();
  await expect(page.getByRole('dialog')).toHaveCount(0);
  await expect(page.getByRole('article')).toContainText('来自 Mia 的转账');
  await page.getByRole('link', { name: '返回', exact: true }).click();
  await expect(page).toHaveURL(`${base}/#/receive`);
  await page.getByRole('link', { name: '查看收款记录' }).click();
  await page.getByRole('button', { name: '全部', exact: true }).click();
  await expect(page.getByRole('article')).toHaveCount(2);
  await page.screenshot({ path: `test-results/records-zh-${test.info().project.name}.png` });
  await page.getByRole('button', { name: '筛选', exact: true }).click();
  await page.setViewportSize({ width: 350, height: 780 });
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  await page.getByRole('button', { name: '应用', exact: true }).evaluate(button => button.scrollIntoView({ block: 'center' }));
  await page.screenshot({ path: `test-results/filters-zh-${test.info().project.name}.png` });
});

test('nested receipt, help, settings and reservation filters return to the original balance view', async ({ page }) => {
  await mockAccount(page); await seedSession(page);
  await page.route('**/api/v1/user/account-entries?*', route => route.fulfill({ json: envelope({
    entries: [{ ...debit, direction: 'in' }], nextCursor: '',
  }) }));
  await page.route('**/api/v1/user/transfers/' + transfer.idx, route =>
    route.fulfill({ json: envelope({ ...transfer, direction: 'in' }) }));
  await page.route('**/api/v1/user/receive-code', route => route.fulfill({ json: envelope({
    url: 'https://wallet.example/#/pay?code=sample-code', code: 'sample-code', telegramUrl: '',
    user: { ...transfer.counterparty, idx: userIdx },
  }) }));
  const open = (name: string) => page.getByRole('link', { name, exact: true }).click();
  async function backTo(url: string) {
    await open('Back');
    await expect(page).toHaveURL(url);
  }
  const balance = base + '/#/balance?kind=usd_balance&direction=in';
  await page.goto(balance);
  await open('View all');
  await expect(page.getByRole('button', { name: 'Income' })).toHaveAttribute('aria-pressed', 'true');
  const list = page.url();
  await open('Settings');
  await backTo(list);
  await open('View reserved funds');
  await page.getByRole('combobox').selectOption('released');
  await expect(page).toHaveURL(base + '/#/holds?status=released');
  await backTo(list);
  await backTo(balance);

  await open('Receive');
  await open('View incoming payments');
  const incoming = base + '/#/records?kind=usd_balance&direction=in&source=receive';
  await expect(page).toHaveURL(incoming);
  await open(transfer.idx);
  const receipt = base + '/#/transfers/' + transfer.idx;
  await open('Help and feedback');
  await backTo(receipt);
  await backTo(incoming);
  await backTo(base + '/#/receive');
  await backTo(balance);
  await expect(page.getByRole('button', { name: 'Income' })).toHaveAttribute('aria-pressed', 'true');
});

test('a mismatched transfer detail never substitutes another receipt for the selected row', async ({ page }) => {
  await mockAccount(page); await seedSession(page);
  await page.route('**/api/v1/user/account-entries?*', route => route.fulfill({ json: envelope({ entries: [debit], nextCursor: '' }) }));
  let mismatch = true;
  await page.route('**/api/v1/user/transfers/' + transfer.idx, route => route.fulfill({
    json: envelope(mismatch ? { ...transfer, idx: '01111111111111111' } : transfer),
  }));
  await page.route('**/api/v1/user/withdrawals*', route => route.fulfill({ json: envelope({ items: [], nextCursor: '' }) }));
  await page.goto(`${base}/#/balance?kind=usd_balance`);
  await expect(page.getByRole('link', { name: transfer.idx })).toBeVisible();
  const before = await page.evaluate(() => history.length);
  await page.getByRole('button', { name: 'Expenses', exact: true }).click();
  await expect(page).toHaveURL(/direction=out/);
  expect(await page.evaluate(() => history.length)).toBe(before);
  await page.getByRole('link', { name: transfer.idx }).click();
  await expect(page.getByRole('alert')).toBeVisible();
  await expect(page.getByText('Transfer completed')).toHaveCount(0);
  mismatch = false;
  await page.getByRole('button', { name: 'Try again' }).click();
  await expect(page.getByRole('article')).toContainText(transfer.idx);
  await page.getByRole('link', { name: 'Back', exact: true }).click();
  await expect(page).toHaveURL(`${base}/#/balance?kind=usd_balance&direction=out`);
  await expect(page.getByRole('region', { name: 'USD balance' })).toContainText('Available');
  await expect(page.getByRole('button', { name: 'Expenses' })).toHaveAttribute('aria-pressed', 'true');
});

test('statement shortcuts use loaded days, leave drafts uncommitted, and return from the credited task', async ({ page }) => {
  await mockAccount(page); await seedSession(page);
  await page.addInitScript(() => localStorage.setItem('dexwallet:user:language', 'zh-CN'));
  const grant = { ...points, businessIdx: '02222222222222222', amount: '100', balanceAfter: '100',
    createdAt: '2026-10-29T13:58:00Z', taskTitle: '关注频道任务' };
  const incoming = { ...debit, idx: 'incoming', businessIdx: '03333333333333333', amount: '50.00', balanceAfter: '55.00',
    direction: 'in', counterpartyNickname: 'Mia' };
  let reads = 0;
  await page.route('**/api/v1/user/account-entries?*', route => {
    reads++;
    return route.fulfill({ json: envelope({ entries: [incoming, { ...debit, counterpartyNickname: 'Jordan', balanceAfter: '5.00' }, grant], nextCursor: '' }) });
  });
  await page.route('**/api/v1/user/reward-grants/' + grant.businessIdx, route => route.fulfill({ json: envelope({
    idx: grant.businessIdx, taskIdx: '01234567890123456', completionIdx: '04567890123456789', taskTitle: grant.taskTitle,
    reason: 'own_task', points: '100', createdAt: grant.createdAt, rewardUsd: '0.00', proDelta: '0',
    proBefore: '1000', proAfter: '1000', wasPro: false, unlockedPro: false, voucherIdx: '06567890123456789',
  }) }));
  const button = (name: string) => page.getByRole('button', { name, exact: true });
  await page.goto(base + '/#/records');
  await expect(page.getByRole('article')).toHaveCount(3);
  const initialReads = reads;
  await expect(page.getByText('转账给 Jordan')).toBeVisible();
  await expect(page.getByRole('list').getByText(/2026年\s*10月\s*30日/)).toHaveCount(1);
  await page.screenshot({ path: `test-results/statement-${test.info().project.name}.png` });
  await button('筛选').click();
  await button('美元余额').click();
  await page.mouse.click(8, 8);
  await expect(page.getByRole('dialog')).toHaveCount(0);
  await button('筛选').click();
  await expect(button('全部账户')).toHaveAttribute('aria-pressed', 'true');
  await page.getByRole('button', { name: /10月\s*29日/ }).click();
  await button('应用').click();
  await expect(page.getByRole('article')).toHaveCount(1);
  await page.getByRole('link', { name: grant.businessIdx }).click();
  await expect(page.getByText(grant.taskTitle)).toBeVisible();
  await expect(page.getByText(grant.businessIdx)).toBeVisible();
  await expect(page.getByText('+100', { exact: false })).toBeVisible();
  await page.screenshot({ path: `test-results/statement-grant-${test.info().project.name}.png` });
  await page.getByRole('link', { name: '返回', exact: true }).click();
  await expect(page.getByRole('article')).toHaveCount(1);
  await button('筛选').click();
  await button('重置').click();
  await button('应用').click();
  await expect(page.getByRole('article')).toHaveCount(3);
  expect(reads).toBe(initialReads);
});

test('payment history marks only completed outbound transfers and preserves requested amounts', async ({ page }) => {
  await mockAccount(page); await seedSession(page);
  const completed = { businessType: 'transfer', businessIdx: debit.businessIdx, amountUsd: '5.00',
    counterpartyNickname: 'Mia', status: 'completed', createdAt: debit.createdAt };
  await page.route('**/api/v1/user/business-records?*', route => route.fulfill({ json: envelope({
    items: [completed, { ...completed, businessIdx: recipientIdx, status: 'failed' }], nextCursor: '',
  }) }));
  await page.goto(base + '/#/records?view=payments');
  const rows = page.getByRole('article');
  await expect(rows.first()).toContainText('To Mia');
  await expect(rows.first()).toContainText('−5.00 USD');
  await expect(rows.last()).toContainText('Requested amount');
  await expect(rows.last()).not.toContainText('−5.00 USD');
});
