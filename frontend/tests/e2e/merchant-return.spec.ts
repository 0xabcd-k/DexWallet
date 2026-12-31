import { expect, test } from '@playwright/test';
import { envelope, mockAccount, seedSession } from './auth-fixture';

test('merchant receipt shows the original USDT change before and after its verified return', async ({ page }) => {
  const shareToken = 'f'.repeat(32);
  const url = 'http://127.0.0.1:5173/#/checkout/' + shareToken;
  await mockAccount(page);
  await seedSession(page);
  let received = false;
  await page.route('**/api/v1/user/merchant-checkout', route => route.fulfill({ json: envelope({
    shareToken, idx: '01234567890123456', merchantName: 'Shop', title: 'Order', amountUsd: '12.50',
    state: 'paid', methods: ['chain'], paidMethod: 'chain', paymentIdx: '01234567890123457', feeUsd: '4.4374125',
    paidAt: 1796726000000, expiresAt: 1796727000000, tonChangeDueUsdt: '0.000004',
    ...(received && { tonChangeReceiveHash: 'a'.repeat(64), tonChangeNetworkNano: '2878211', tonChangeFundingNano: '105340', tonChangeChargedUsd: '3.72' }),
  }) }));
  await page.goto(url);
  await expect(page.getByText('Change owed · 0.000004 USDT')).toBeVisible();
  received = true;
  await page.reload();
  await expect(page.getByText('Change received · 0.000004 USDT')).toBeVisible();
  await expect(page.getByText('Change owed', { exact: false })).toHaveCount(0);
  await expect(page.getByText('Network cost of this refund transaction · 2878211 nanoTON')).toBeVisible();
  await expect(page.getByText('TON added to your token wallet · 105340 nanoTON')).toBeVisible();
  await expect(page.getByText('Total charged for the return · 3.72 USD')).toBeVisible();
});

test('expired signed SOL receipt shows that both reservations were released', async ({ page }) => {
  const shareToken = 'a'.repeat(32);
  await mockAccount(page);
  await seedSession(page);
  await page.route('**/api/v1/user/merchant-checkout', route => route.fulfill({ json: envelope({
    shareToken, idx: '01234567890123456', merchantName: 'Shop', title: 'Order', amountUsd: '0.03',
    state: 'open', methods: ['combined'], expiresAt: Date.now() + 60000, solAttemptStatus: 'expired_unpaid',
    solFailureFeeOutcome: 'not_executed', solFailureFeeCapUsd: '0.01', solFailureFeeChargedUsd: '0.00',
  }) }));
  await page.goto('http://127.0.0.1:5173/#/checkout/' + shareToken);
  await expect(page.getByText(/The original transaction expired without payment. Both USD reservations were released/)).toBeVisible();
  await expect(page.getByText('Released before broadcast', {exact:false})).toHaveCount(0);
});

test('checkout checks the original paid receipt before opening the merchant page without payment data', async ({ page, context }) => {
  const shareToken = 'b'.repeat(32), returnUrl = 'https://shop.example/receipt';
  const url = 'http://127.0.0.1:5173/#/checkout/' + shareToken + '?returnUrl=https://other.example';
  await mockAccount(page);
  await seedSession(page);
  const receipt = { shareToken, idx: '01234567890123456', merchantName: 'Shop', title: 'Order', amountUsd: '12.50',
    state: 'paid', methods: ['balance'], paidMethod: 'balance', paymentIdx: '01234567890123457', feeUsd: '0.00',
    paidAt: Date.now(), expiresAt: Date.now() + 900000, returnUrl };
  let response = receipt, reads = 0;
  await page.route('**/api/v1/user/merchant-checkout', route => {
    expect(route.request().postDataJSON()).toEqual({ code: shareToken });
    reads++;
    return route.fulfill({ json: envelope(response) });
  });
  const visits: string[] = [];
  await context.route('https://shop.example/**', route => {
    visits.push(route.request().url());
    expect(route.request().headers().referer).toBeUndefined();
    return route.fulfill({ contentType: 'text/html', body: '<title>Thank you</title>' });
  });
  const start = page.getByRole('button', { name: /Return to merchant/ });
  const open = page.getByRole('link', { name: 'Continue to shop.example' });
  await page.goto(url);
  await expect(start).toContainText('shop.example');
  await expect(open).toHaveCount(0);
  expect(visits).toEqual([]);
  const beforeCheck = reads;
  await start.click();
  await expect(open).toHaveAttribute('href', returnUrl);
  expect(reads).toBe(beforeCheck + 1);
  await expect(open).toHaveAttribute('rel', 'noopener noreferrer');
  await page.getByRole('button', { name: 'Cancel' }).click();
  await expect(open).toHaveCount(0);
  response = { ...receipt, returnUrl: 'https://shop.example/new' };
  await start.click();
  await expect(page.getByText(/return link is unavailable/)).toBeVisible();
  await expect(page.locator('a[href^="https:"]')).toHaveCount(0);
  expect(visits).toEqual([]);
  response = receipt;
  await page.getByRole('button', { name: 'Check order status' }).click();
  await start.click();
  await expect(open).toHaveAttribute('referrerpolicy', 'no-referrer');
  const popup = page.waitForEvent('popup');
  await open.click();
  const site = await popup;
  await expect(site).toHaveTitle('Thank you');
  expect(await site.evaluate(() => window.opener === null)).toBe(true);
  expect(visits).toEqual([returnUrl]);
  await expect(page).toHaveURL(url);
});

for (const [scenario, change] of Object.entries({
  'another payer': { paymentIdx: '' },
  'payment in progress': { state: 'processing' },
  'an invalid destination': { returnUrl: 'javascript:alert(1)' },
  'a disabled destination': { returnUrl: '' },
})) {
  test('checkout hides the return action for ' + scenario, async ({ page }) => {
    await mockAccount(page);
    await seedSession(page);
    const shareToken = 'c'.repeat(32);
    const receipt = { shareToken, idx: '01234567890123456', merchantName: 'Shop', title: 'Order', amountUsd: '12.50',
      methods: ['balance'], state: 'paid', paidMethod: 'balance', paymentIdx: '01234567890123457',
      returnUrl: 'https://shop.example/receipt', ...change };
    await page.route('**/api/v1/user/merchant-checkout', route => route.fulfill({ json: envelope(receipt) }));
    await page.goto('http://127.0.0.1:5173/#/checkout/' + shareToken + '?returnUrl=https://other.example');
    await expect(page.getByText(receipt.state === 'paid' ? 'Order paid' : 'Payment processing', { exact: true })).toBeVisible();
    await expect(page.getByRole('button', { name: /Return to merchant/ })).toHaveCount(0);
    await expect(page.locator('a[href^="https:"]')).toHaveCount(0);
  });
}

test('a failed refresh or a different order cannot replace the original payment in progress', async ({ page }) => {
  const shareToken = 'd'.repeat(32);
  await mockAccount(page);
  await seedSession(page);
  const order = { shareToken, idx: '01234567890123456', merchantName: 'Art shop', title: 'Ink', amountUsd: '7.50',
    state: 'processing', methods: ['balance'], expiresAt: Date.now() + 60000 };
  const paid = { ...order, state: 'paid', paymentIdx: '01234567890123457', feeUsd: '0.00', paidMethod: 'balance', paidAt: Date.now() };
  let response: 'original' | 'slow' | 'mismatch' | 'paid' = 'original';
  let writes = 0;
  let resume!: () => void;
  const wait = new Promise<void>(resolve => { resume = resolve; });
  await page.route('**/api/v1/user/merchant-checkout', async route => {
    if (response === 'slow') { await wait; return route.abort(); }
    const data = response === 'original' ? order : response === 'mismatch' ? { ...order, state: 'open', idx: '01234567890123458', balancePaymentAvailable: true } : paid;
    return route.fulfill({ json: envelope(data) });
  });
  await page.route('**/api/v1/user/merchant-checkout/pay-balance', route => { writes++; return route.abort(); });
  await page.goto('http://127.0.0.1:5173/#/checkout/' + shareToken);
  const check = page.getByRole('button', { name: 'Check order status' });
  const summary = page.locator('.checkout-summary');
  await expect(summary).toContainText('7.50 USD');
  response = 'slow';
  await check.click();
  await expect(page.getByRole('button', { name: 'Checking…' })).toBeDisabled();
  await expect(summary).toContainText('Art shop');
  resume();
  await expect(page.getByRole('alert')).toBeVisible();
  await expect(summary).toContainText('7.50 USD');
  response = 'mismatch';
  await check.click();
  await expect(page.getByRole('alert')).toBeVisible();
  await expect(summary).toContainText(order.idx);
  await expect(page.getByRole('button', { name: 'Confirm payment', exact: true })).toHaveCount(0);
  response = 'paid';
  await check.click();
  await expect(summary).toContainText('Order paid');
  await page.getByRole('button', { name: 'View details' }).click();
  await expect(page.locator('.result-facts')).toContainText('0.00 USD');
  await page.getByRole('button', { name: 'Transaction information' }).click();
  const panel = page.getByRole('dialog');
  await expect(panel).toContainText(paid.paymentIdx);
  await expect(panel).toContainText(order.idx);
  expect(writes).toBe(0);
});
