import { expect, test } from '@playwright/test';
import { envelope, mockAccount, telegramLaunch } from './auth-fixture';

const base = 'http://127.0.0.1:5173';
const idx = '01234567890123456';
const other = '01234567890123457';
const detail = `**/api/v1/user/withdrawals/${idx}`;
const order = {
  idx, assetId: 'solana-devnet:sol', recipient: '9ucco3Ath4uS71gyfHggdo9jXzUnhkRr5oPHp8qVUVGf',
  totalUsd: '5.00', feeQuantity: '0.000005', netQuantity: '0.001245', usdPerCoin: '4000',
  rateSource: 'test_sheet', feeUsd: '0.02', status: 'failure_review', expiresAt: 1,
  txSignature: '4XiXjhvMfwj9v1TLZaheorDWX35DN12mhFYoa6sGKom2t9ptgkzw1ioQ2K5ayzFqsM9s3GfLZxyDZHGjFs4R2eWy',
  failureFeeRule: 'a05_sol_failure_v1', failureSlot: 527602972, failureActualFeeQuantity: '0.000005',
  failureActualFeeUsd: '0.02', failureUserFeeUsd: '0.00', failureHeldUsd: '0.02', failureReturnedUsd: '4.98',
};
const feeHold = { idx: 'fee-hold', businessIdx: idx, businessType: 'withdrawal_fee', amount: '0.02',
  unit: 'USD', status: 'held', reason: '', holdVoucherIdx: 'voucher', resolvedVoucherIdx: '',
  createdAt: '2026-11-30T08:00:00Z', resolvedAt: '' };
const entry = { idx: 'entry', businessIdx: idx, businessType: 'withdrawal', voucherIdx: 'original-voucher',
  action: 'release', balancePart: 'available', activity: 'released', kind: 'usd_balance', unit: 'USD',
  direction: 'in', amount: '5.00', balanceAfter: '5.00', createdAt: feeHold.createdAt };

test('Telegram opens the same read-only withdrawal from a USD entry and its separate fee hold', async ({ page }) => {
  await mockAccount(page);
  let resolved = false;
  const financialRequests: string[] = [];
  page.on('request', req => {
    if (/\/v1\/user\/(withdrawals|withdrawal-channel|deposit-quotes)/.test(req.url())) {
      financialRequests.push(req.method() + ' ' + new URL(req.url()).pathname);
    }
  });
  await page.route('**/api/v1/user/account-entries?*', route => {
    const query = new URL(route.request().url()).searchParams;
    if (query.get('limit') === '3') return route.fulfill({ json: envelope({ entries: [], nextCursor: '' }) });
    expect(query.get('kind')).toBe('usd_balance');
    return route.fulfill({ json: envelope({ entries: [entry], nextCursor: '' }) });
  });
  await page.route('**/api/v1/user/account-holds?*', route => route.fulfill({ json: envelope({ holds: [feeHold], nextCursor: '' }) }));
  await page.route(detail, route => route.fulfill({ json: envelope(resolved
    ? { ...order, status: 'failed', failureDecision: 'platform_fault', failurePlatformCostUsd: '0.02', failureHeldUsd: '0.00', failureReturnedUsd: '5.00' }
    : order) }));
  await page.goto(`${base}/#${telegramLaunch()}`);
  await page.waitForURL('**/#/wallet');
  await page.getByRole('link', { name: 'USD balance', exact: true }).click();
  await page.getByRole('link', { name: idx }).click();
  const receipt = page.getByRole('region', { name: 'Withdrawal details' });
  await expect(receipt).toContainText('Transfer failed · fee under review');
  await expect(receipt.getByText('Returned to USD balance').locator('xpath=following-sibling::dd[1]')).toHaveText('$4.98');
  await expect(receipt.getByRole('button')).toHaveCount(2);
  await expect(receipt.getByRole('button', { name: 'Refresh status' })).toBeEnabled();
  await receipt.getByRole('button', { name: 'Transaction information' }).click();
  const information = page.getByRole('dialog', { name: 'Transaction information' });
  await expect(information).toContainText(idx);
  await expect(information).toContainText(order.txSignature);
  await information.getByRole('button', { name: 'Close', exact: true }).click();
  await expect(information).toHaveCount(0);
  await page.getByRole('link', { name: 'Back', exact: true }).click();
  await expect(page).toHaveURL(`${base}/#/balance?kind=usd_balance`);
  await page.locator('a[href="#/holds?status=held"]').click();
  await page.getByRole('link', { name: idx }).click();
  await expect(receipt).toContainText('Transfer failed · fee under review');
  resolved = true;
  await receipt.getByRole('button', { name: 'Refresh status' }).click();
  await expect(receipt).toContainText('Platform responsibility');
  await expect(receipt.getByText('Returned to USD balance').locator('xpath=following-sibling::dd[1]')).toHaveText('$5.00');
  await page.getByRole('link', { name: 'Back', exact: true }).click();
  await expect(page).toHaveURL(`${base}/#/holds?status=held`);
  await page.getByRole('link', { name: 'Back', exact: true }).click();
  await expect(page).toHaveURL(`${base}/#/balance?kind=usd_balance`);
  expect([...new Set(financialRequests)]).toEqual([`GET /api/v1/user/withdrawals/${idx}`]);
});

test('sign-in returns to the original receipt and retry rejects a different order', async ({ page }) => {
  await mockAccount(page);
  let mismatched = true;
  await page.route(detail, route => route.fulfill({ json: envelope({ ...order, idx: mismatched ? other : idx }) }));
  await page.goto(`${base}/#/withdrawals/${idx}`);
  await page.getByLabel('Email', { exact: true }).fill('Alice@example.com');
  await page.getByRole('button', { name: 'Send code', exact: true }).click();
  await page.getByLabel('Verification code', { exact: true }).fill('123456');
  await page.getByRole('button', { name: 'Sign in', exact: true }).click();
  await expect(page).toHaveURL(`${base}/#/withdrawals/${idx}`);
  await expect(page.getByRole('alert')).toBeVisible();
  await expect(page.getByRole('article')).toHaveCount(0);
  mismatched = false;
  await page.getByRole('button', { name: 'Try again' }).click();
  await expect(page.getByRole('article')).toContainText(idx);
  await page.evaluate(id => { location.hash = '/withdrawals/' + id; }, other);
  await expect(page.getByRole('alert')).toBeVisible();
  await expect(page.getByRole('article')).toHaveCount(0);
});
