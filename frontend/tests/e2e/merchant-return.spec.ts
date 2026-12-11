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
