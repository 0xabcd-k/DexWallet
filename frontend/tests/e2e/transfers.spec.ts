import { test, expect, type Page } from '@playwright/test';
import { envelope, mockAccount, seedSession, telegramLaunch, userIdx } from './auth-fixture';
const base = 'http://127.0.0.1:5173';
const personalCode = (idx: string) => Buffer.from(JSON.stringify([1, 'account', idx, 'fake-signature-for-routing-only'])).toString('base64url');
const recipientIdx = '09876543210987654';
const result = { idx: '01111111111111111', counterparty: { idx: recipientIdx, nickname: 'Recipient', avatarUrl: '' }, amount: '10.00', fee: '0.00', direction: 'out', unit: 'USD', status: 'completed', createdAt: '2026-11-13T00:00:00Z' };
const policy = { plan: { idx: '02222222222222222', name: 'Default', minAmount: '0.01', maxAmount: '100.00', dailyOutgoingLimit: '500.00' }, usedToday: '0.00', remainingToday: '500.00', resetAt: new Date(Date.now() + 86400000).toISOString(), restrictedUntil: '' };
async function fixture(page: Page) {
  await mockAccount(page); await seedSession(page);
  await page.route('**/api/v1/user/transfer-policy', route => route.fulfill({ json: envelope(policy) }));
  await page.route('**/api/v1/user/transfer-targets/resolve', route => route.fulfill({ json: envelope(result.counterparty) }));
  await page.route('**/api/v1/user/accounts', route => route.fulfill({ json: envelope({ accounts: [
    { kind: 'usd_balance', unit: 'USD', balance: '20.00', heldBalance: '0.00', totalBalance: '20.00' },
    { kind: 'reward_usd', unit: 'USD', balance: '0.00', heldBalance: '0.00', totalBalance: '0.00' },
    { kind: 'task_points', unit: 'POINT', balance: '0', heldBalance: '0', totalBalance: '0' },
  ] }) }));
}
async function review(page: Page, amount = '10') {
  await page.goto(`${base}/#/pay?manual=1`);
  await page.getByLabel('Recipient ID', { exact: true }).fill(recipientIdx);
  await page.getByLabel('Transfer amount (USD)').fill(amount);
  await page.getByRole('button', { name: 'Continue', exact: true }).click();
  await expect(page.getByRole('heading', { name: 'Review payment' })).toBeVisible();
}
test.use({ viewport: { width: 390, height: 844 } });
test('payment requires explicit review, persists before sending and recovers lost response without resending', async ({ page }) => {
  await fixture(page); let writes = 0; let submittedKey = ''; let visible = false;
  await page.route('**/api/v1/user/transfers', async route => {
    writes++; const input = route.request().postDataJSON() as { requestKey: string; recipientIdx: string; amount: string };
    submittedKey = input.requestKey;
    const saved = await page.evaluate(idx => JSON.parse(localStorage.getItem(`dexwallet:user:pending-transfer:dexwallet_test:${idx}`)!), userIdx);
    expect(saved).toEqual(input); visible = true; await route.abort();
  });
  await page.route('**/api/v1/user/transfers/by-request/*', route => route.fulfill(visible ? { json: envelope(result) } : { status: 404, json: { code: 'NOT_FOUND', message: 'absent', traceId: 'test' } }));
  await review(page); expect(writes).toBe(0);
  await expect(page.locator('.payment-review')).toContainText(recipientIdx);
  await page.screenshot({ path: `test-results/payment-review-${test.info().project.name}.png`, fullPage: true });
  await expect(page.getByRole('button', { name: 'Confirm payment', exact: true })).toBeEnabled();
  await page.getByRole('button', { name: 'Confirm payment', exact: true }).click();
  await expect(page.getByText('Payment awaiting confirmation')).toBeVisible();
  expect(submittedKey.length).toBeGreaterThanOrEqual(16);
  await page.reload(); await expect(page.getByText('Transfer completed')).toBeVisible(); expect(writes).toBe(1);
  expect(await page.evaluate(idx => localStorage.getItem(`dexwallet:user:pending-transfer:dexwallet_test:${idx}`), userIdx)).toBeNull();
});
test('unknown query is not proof of failure and retry keeps the original key', async ({ page }) => {
  await fixture(page); const keys: string[] = []; let first = true;
  await page.route('**/api/v1/user/transfers', route => { keys.push(route.request().postDataJSON().requestKey); if (first) { first = false; return route.abort(); } return route.fulfill({ json: envelope(result) }); });
  await page.route('**/api/v1/user/transfers/by-request/*', route => route.fulfill({ status: 404, json: { code: 'NOT_FOUND', message: 'absent', traceId: 'test' } }));
  await review(page); await page.getByRole('button', { name: 'Confirm payment', exact: true }).click();
  await page.reload(); await expect(page.getByText('The original result is unconfirmed.', { exact: false })).toBeVisible(); expect(keys).toHaveLength(1);
  await page.getByRole('button', { name: 'Review original payment' }).click();
  await page.getByRole('button', { name: 'Confirm payment', exact: true }).click();
  await expect(page.getByText('Transfer completed')).toBeVisible(); expect(keys).toHaveLength(2); expect(keys[1]).toBe(keys[0]);
});
test('insufficient balance and binding restriction keep confirmation disabled', async ({ page }) => {
  await fixture(page); await review(page, '21');
  await expect(page.getByText('Insufficient balance', { exact: true })).toBeVisible(); await expect(page.getByRole('button', { name: 'Confirm payment', exact: true })).toBeDisabled();
  await expect(page.getByRole('alert')).toContainText('Short by 1.00 USD');
  await page.getByRole('button', { name: 'Edit amount' }).click();
  await expect(page.getByLabel('Transfer amount (USD)')).toHaveValue('21');
  await page.route('**/api/v1/user/transfer-policy', route => route.fulfill({ json: envelope({ ...policy, restrictedUntil: new Date(Date.now() + 86400000).toISOString() }) }));
  await page.getByLabel('Transfer amount (USD)').fill('10'); await page.getByRole('button', { name: 'Continue', exact: true }).click();
  await expect(page.getByRole('button', { name: 'Confirm payment', exact: true })).toBeDisabled();
  await expect(page.getByText('Payments are restricted after identity replacement until the time below.')).toBeVisible();
});
test('personal transfers check their own restriction independently from merchant payments', async ({ page }) => {
  await fixture(page);
  let transferRestricted = false;
  await page.route('**/api/v1/user/transfer-policy', route => route.fulfill({ json: envelope({
    ...policy, transferRestricted, merchantPaymentRestricted: !transferRestricted,
  }) }));
  await review(page);
  const confirm = page.getByRole('button', { name: 'Confirm payment', exact: true });
  await expect(confirm).toBeEnabled();
  transferRestricted = true;
  await page.reload();
  await review(page);
  await expect(confirm).toBeDisabled();
  await expect(page.getByRole('alert')).toContainText('New transactions of this type are restricted');
  await expect(page.getByText(/identity replacement/)).toHaveCount(0);
});
test('receive page renders a reusable QR without amount and personal links reject fixed amounts', async ({ page }) => {
  await fixture(page); await page.route('**/api/v1/user/receive-code', route => route.fulfill({ json: envelope({ user: { idx: userIdx, nickname: 'Payer', avatarUrl: '' }, code: 'sample-code', url: 'https://wallet.example/#/pay?code=sample-code', telegramUrl: '' }) }));
  await page.goto(`${base}/#/receive`); await expect(page.getByRole('img', { name: 'Personal receive QR code' })).toBeVisible();
  await expect(page.getByText('This reusable code has no fixed amount.', { exact: false })).toBeVisible();
  await expect(page.getByLabel('Transfer amount (USD)')).toHaveCount(0);
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  await page.screenshot({ path: `test-results/receive-code-${test.info().project.name}.png`, fullPage: true });
  await page.getByRole('tab', { name: 'Receive on chain' }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Got it' }).click();
  await expect(page.getByRole('tab', { name: 'Receive to balance' })).toHaveAttribute('aria-selected', 'true');
  await expect(page.getByRole('img', { name: 'Personal receive QR code' })).toBeVisible();
  await page.goto(`${base}/#/pay?code=sample-code&amount=10`); await expect(page.getByRole('alert')).toContainText('Personal codes do not support fixed amounts');
});

const chainCode = 'com.dexwallet.app://chain-transfer?address=0x0000000000000000000000000000000000000001&asset=base-sepolia%3Aeth&network=base-sepolia&v=1';
async function openMiniApp(page: Page) {
  await fixture(page);
  await page.goto(`${base}/#${telegramLaunch()}`);
  await page.waitForURL('**/#/wallet');
}
function financialRequests(page: Page) {
  const paths: string[] = [];
  page.on('request', request => {
    const path = new URL(request.url()).pathname;
    if (path.startsWith('/api/v1/user/') && !path.includes('/auth/') &&
        (request.method() !== 'GET' || /chain-assets|deposit-quote|withdrawal|transfer-policy/.test(path))) {
      paths.push(request.method() + ' ' + path);
    }
  });
  return paths;
}
test('Mini App keeps the recipient and opens only the guide for a wallet-funded top-up', async ({ page }) => {
  await openMiniApp(page);
  await page.evaluate(() => { location.hash = '/pay?manual=1'; });
  await page.getByLabel('Recipient ID', { exact: true }).fill(recipientIdx);
  await page.getByLabel('Transfer amount (USD)').fill('10');
  await page.getByRole('button', { name: 'Continue', exact: true }).click();
  await expect(page.getByRole('heading', { name: 'Review payment' })).toBeVisible();
  const requests = financialRequests(page);
  await page.getByRole('button', { name: 'Pay from a blockchain wallet' }).click();
  await expect(page.getByRole('dialog')).toContainText('verify the recipient again');
  await page.getByRole('button', { name: 'Got it' }).click();
  await expect(page.getByText(recipientIdx, { exact: true })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Confirm payment', exact: true })).toBeEnabled();
  expect(requests).toEqual([]);
});
test('Mini App routes pasted chain codes and raw address links to the guide before any payment', async ({ page }) => {
  await openMiniApp(page);
  const requests = financialRequests(page);
  await page.evaluate(() => { location.hash = '/pay?manual=1'; });
  await page.getByLabel('Transfer amount (USD)').fill('12.34');
  await page.getByRole('tab', { name: 'Transfer on chain' }).click();
  await page.getByRole('button', { name: 'Got it' }).click();
  await expect(page.getByRole('tab', { name: 'Transfer to balance' })).toHaveAttribute('aria-selected', 'true');
  await page.getByRole('button', { name: 'Paste', exact: true }).click();
  await page.getByLabel('Receive link or code').fill(chainCode);
  await page.getByRole('dialog').getByRole('button', { name: 'Continue' }).click();
  await page.getByRole('button', { name: 'Got it' }).click();
  await expect(page.getByLabel('Receive link or code')).toHaveValue(chainCode);
  await page.getByRole('button', { name: 'Cancel' }).click();
  await expect(page.getByLabel('Transfer amount (USD)')).toHaveValue('12.34');
  await page.evaluate(() => { location.hash = '/pay?code=0x0000000000000000000000000000000000000001'; });
  await expect(page.getByRole('dialog')).toContainText('Use the DexWallet App for on-chain payments');
  expect(requests).toEqual([]);
});
test('replacement warning can be cancelled without sending identity mutation', async ({ page }) => {
  const state = await mockAccount(page); state.telegram = true; await seedSession(page); let mutations = 0;
  page.on('request', r => { if (r.url().endsWith('/identities/email/verify')) mutations++; });
  await page.goto(`${base}/#/settings`); await page.getByRole('button', { name: 'Replace', exact: true }).first().click();
  await page.getByLabel('Email', { exact: true }).fill('New@example.com'); await page.getByRole('button', { name: 'Send code', exact: true }).click();
  await page.getByLabel('Verification code', { exact: true }).fill('123456'); await page.getByRole('button', { name: 'Verify and link' }).click();
  await expect(page.getByText('Replacing this identity pauses payments', { exact: false })).toBeVisible(); await page.getByRole('dialog').getByRole('button', { name: 'Cancel', exact: true }).click();
  expect(mutations).toBe(0); expect(state.email).toBe('Alice@example.com');
});

test('email login returns to scanned target and never submits automatically', async ({ page }) => {
  await mockAccount(page);
  await page.route('**/user/transfer-targets/resolve', route => {
    expect(route.request().postDataJSON()).toEqual({ receiveCode: personalCode(recipientIdx) });
    return route.fulfill({ json: envelope(result.counterparty) });
  }); let submissions = 0;
  page.on('request', r => { if (r.url().endsWith('/user/transfers') && r.method() === 'POST') submissions++; });
  await page.goto(`${base}/#/pay?code=${personalCode(recipientIdx)}`);
  await page.getByLabel('Email', { exact: true }).fill('Alice@example.com'); await page.getByRole('button', { name: 'Send code', exact: true }).click();
  await page.getByLabel('Verification code', { exact: true }).fill('123456'); await page.getByRole('button', { name: 'Sign in', exact: true }).click();
  await expect(page).toHaveURL(`${base}/#/pay?code=${personalCode(recipientIdx)}`); await expect(page.getByLabel('Recipient ID')).toHaveValue(recipientIdx); expect(submissions).toBe(0);
});

test('Telegram payment launch preserves the code through silent login without sending funds', async ({ page }) => {
  await mockAccount(page);
  await page.route('**/user/transfer-targets/resolve', route => {
    expect(route.request().postDataJSON()).toEqual({ receiveCode: personalCode(recipientIdx) });
    return route.fulfill({ json: envelope(result.counterparty) });
  }); let writes = 0;
  page.on('request', r => { if (r.url().endsWith('/user/transfers') && r.method() === 'POST') writes++; });
  const code = Buffer.from(JSON.stringify([1, 'account', recipientIdx, 'fake-signature-for-routing-only'])).toString('base64url');
  const init = new URLSearchParams({ user: JSON.stringify({ id: 7, first_name: 'Test' }), start_param: code, auth_date: `${Math.floor(Date.now() / 1000)}`, hash: 'b'.repeat(64), signature: 'unverified-fixture' });
  const launch = new URLSearchParams({ tgWebAppData: init.toString(), tgWebAppVersion: '8.0', tgWebAppPlatform: 'web', tgWebAppThemeParams: '{}' });
  await page.goto(`${base}/#${launch}`); await expect(page).toHaveURL(`${base}/#/pay?code=${code}`);
  await expect(page.getByLabel('Recipient ID')).toHaveValue(recipientIdx); expect(writes).toBe(0);
});

test('changing the scanned target discards an in-flight payment review', async ({ page }) => {
  await fixture(page); let release: () => void = () => {}; let started: () => void = () => {};
  const blocked = new Promise<void>(resolve => { release = resolve; }); const reading = new Promise<void>(resolve => { started = resolve; });
  const other = '01111111111111111';
  await page.route('**/api/v1/user/transfer-policy', async route => {
    started(); await blocked; await route.fulfill({ json: envelope(policy) });
  });
  await page.route('**/api/v1/user/transfer-targets/resolve', route => route.fulfill({ json: envelope(
    route.request().postDataJSON().receiveCode ? { ...result.counterparty, idx: other } : result.counterparty,
  ) }));
  try {
    await page.goto(`${base}/#/pay?manual=1`); await page.getByLabel('Recipient ID', { exact: true }).fill(recipientIdx); await page.getByLabel('Transfer amount (USD)').fill('10');
    await page.getByRole('button', { name: 'Continue', exact: true }).click(); await reading;
    await page.evaluate(target => { location.hash = '/pay?code=' + target; }, personalCode(other));
    await expect(page.getByLabel('Recipient ID')).toHaveValue(other);
    release(); await expect(page.getByLabel('Transfer amount (USD)')).toBeEnabled();
    await expect(page.getByLabel('Transfer amount (USD)')).toHaveValue('');
    await expect(page.getByRole('button', { name: 'Confirm payment', exact: true })).toHaveCount(0);
  } finally { release(); }
});

test('Mini App download and return preserve USD receive and only open the configured official link on click', async ({ page }) => {
  await openMiniApp(page);
  const requests = financialRequests(page);
  const events: unknown[] = [];
  await page.exposeFunction('recordBridgeEvent', (name: string, payload: string) => events.push([name, JSON.parse(payload)]));
  await page.evaluate(() => { Object.assign(window, { TelegramWebviewProxy: { postEvent: Reflect.get(window, 'recordBridgeEvent') } }); });
  let codes = 0;
  await page.route('**/user/receive-code', route => {
    codes++;
    return route.fulfill({ json: envelope({ user: { ...result.counterparty, idx: userIdx }, code: 'sample-code', url: 'https://wallet.example/#/pay?code=sample-code', telegramUrl: '' }) });
  });
  await page.evaluate(() => { location.hash = '/receive?tab=chain'; });
  await expect(page).toHaveURL(base + '/#/download-app');
  expect(codes).toBe(0);
  await page.getByRole('link', { name: 'Back' }).click();
  await expect(page.getByRole('img', { name: 'Personal receive QR code' })).toBeVisible();
  const before = codes;
  const qr = page.getByRole('img', { name: 'Personal receive QR code' });
  const original = await qr.getAttribute('src');
  await page.getByRole('tab', { name: 'Receive on chain' }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Got it' }).click();
  await expect(page.getByRole('tab', { name: 'Receive to balance' })).toHaveAttribute('aria-selected', 'true');
  await expect(page).toHaveURL(base + '/#/receive');
  expect(await qr.getAttribute('src')).toBe(original);
  expect(codes).toBe(before);
  for (const path of ['/balance/withdraw', '/chain-assets', '/sol-surplus', '/sol-supplements', '/chain-transfer?request=old-order', '/local-wallets', '/wallet-connections']) {
    await page.evaluate(value => { location.hash = value; }, path);
    await expect(page).toHaveURL(base + '/#/download-app');
    await expect(page.getByRole('link', { name: 'Back' })).toHaveAttribute('href', '#/wallet');
  }
  await page.evaluate(() => { location.hash = '/balance'; });
  const modal = page.getByRole('dialog');
  for (const [name, text] of [['Top up', 'top up your USD balance'], ['Withdraw', 'withdraw USD to a crypto wallet']] as const) {
    await page.getByRole('button', { name, exact: true }).click();
    await expect(modal).toContainText(text);
    await modal.getByRole('button', { name: 'Got it' }).click();
    await expect(modal).toHaveCount(0);
    await expect(page).toHaveURL(base + '/#/balance');
  }
  await page.getByRole('button', { name: 'Top up', exact: true }).click();
  const download = page.getByRole('link', { name: 'Download the DexWallet App' });
  const url = process.env.DEXWALLET_APP_DOWNLOAD_URL;
  expect(events).toEqual([]);
  if (url) {
    await expect(download).toHaveAttribute('href', new URL(url).href);
    await download.click();
    await expect.poll(() => events).toEqual([['web_app_open_link', { url: new URL(url).href }]]);
    await expect(page).toHaveURL(base + '/#/balance');
  } else {
    await expect(modal.getByRole('status')).toHaveText('The official App download is not available yet.');
    await expect(download).toHaveCount(0);
  }
  await modal.getByRole('button', { name: 'Got it' }).click();
  await page.getByRole('link', { name: 'Receive', exact: true }).click();
  await expect(page.getByRole('img', { name: 'Personal receive QR code' })).toBeVisible();
  expect(requests).toEqual([]);
});

test('Mini App switching away after a lost payment response recovers the original transfer exactly once', async ({ page, browser }) => {
  await openMiniApp(page);
  let key = '';
  const writes: string[] = [], recovered: string[] = [];
  await page.route('**/api/v1/user/transfers', route => {
    key = route.request().postDataJSON().requestKey;
    writes.push(key);
    return route.abort();
  });
  await page.route('**/user/transfers/by-request/*', route => {
    recovered.push(new URL(route.request().url()).pathname.split('/').pop()!);
    return route.fulfill({ json: envelope(result) });
  });
  await page.evaluate(() => { location.hash = '/pay?manual=1'; });
  await page.getByLabel('Recipient ID', { exact: true }).fill(recipientIdx);
  await page.getByLabel('Transfer amount (USD)').fill('10');
  await page.getByRole('button', { name: 'Continue', exact: true }).click();
  await page.getByRole('button', { name: 'Confirm payment', exact: true }).click();
  await expect(page.getByText('Payment awaiting confirmation')).toBeVisible();
  await page.evaluate(() => { location.hash = '/balance'; });
  await page.getByRole('button', { name: 'Withdraw', exact: true }).click();
  await expect(page.getByRole('dialog')).toContainText('withdraw USD');
  await expect(page).toHaveURL(base + '/#/balance');

  const other = await browser.newPage();
  try {
    await fixture(other);
    const requests = financialRequests(other);
    await other.route('**/user/transfers/' + result.idx, route => route.fulfill({ json: envelope(result) }));
    await other.goto(base + '/#/transfers/' + result.idx);
    await expect(other.getByRole('heading', { name: 'Transfer completed' })).toBeVisible();
    expect(requests).toEqual([]);
  } finally { await other.close(); }

  await page.getByRole('dialog').getByRole('button', { name: 'Got it' }).click();
  await page.evaluate(code => { location.hash = '/pay?code=' + encodeURIComponent(code); }, chainCode);
  await expect(page.getByText('Transfer completed')).toBeVisible();
  await expect(page.getByText(result.idx)).toBeVisible();
  expect(key).not.toBe('');
  expect(writes).toEqual([key]);
  expect(recovered).toEqual([key]);
});

test('a merchant link resumes its fixed order after sign-in and respects Telegram payment methods', async ({ page }) => {
  await mockAccount(page);
  const token = '0123456789abcdef0123456789abcdef';
  const url = base + '/#/checkout/' + token;
  await page.route('**/api/v1/user/merchant-checkout', route => {
    expect(route.request().postDataJSON().code).toBe(token);
    return route.fulfill({ json: envelope({ idx: userIdx, merchantName: 'Book Store', title: 'Guide',
      amountUsd: '4.50', methods: ['balance', 'chain', 'combined'], state: 'open', expiresAt: Date.now() + 900000, shareToken: token }) });
  });
  await page.goto(url);
  await page.getByLabel('Email', { exact: true }).fill('buyer@example.com');
  await page.getByRole('button', { name: 'Send code', exact: true }).click();
  await page.getByLabel('Verification code', { exact: true }).fill('123456');
  await page.getByRole('button', { name: 'Sign in', exact: true }).click();
  await expect(page).toHaveURL(url);
  await expect(page.getByText('4.50 USD')).toBeVisible();

  const launch = new URLSearchParams(telegramLaunch());
  const init = new URLSearchParams(launch.get('tgWebAppData')!);
  init.set('start_param', 'order_' + token);
  launch.set('tgWebAppData', init.toString());
  await page.goto('about:blank'); // Fresh Telegram WebView launch.
  await page.goto(base + '/#' + launch.toString());
  await expect(page).toHaveURL(url);
  await expect(page.getByText('USD balance', { exact: true })).toBeVisible();
  for (const name of ['On-chain payment', 'Balance and on-chain payment']) {
    await page.getByRole('button', { name, exact: true }).click();
    await expect(page.getByText('Continue in the App')).toBeVisible();
    await page.getByRole('button', { name: 'Got it' }).click();
    await expect(page.getByRole('button', { name: 'USD balance' })).toHaveAttribute('aria-pressed', 'true');
    await expect(page).toHaveURL(url);
  }
});

test('Mini App checkout opens only the verified merchant page on explicit confirmation', async ({ page }) => {
  await openMiniApp(page);
  const events: unknown[] = [];
  await page.exposeFunction('recordBridgeEvent', (name: string, payload: string) => events.push([name, JSON.parse(payload)]));
  await page.evaluate(() => { Object.assign(window, { TelegramWebviewProxy: { postEvent: Reflect.get(window, 'recordBridgeEvent') } }); });
  const shareToken = 'e'.repeat(32), returnUrl = 'https://shop.example/receipt';
  await page.route('**/api/v1/user/merchant-checkout', route => route.fulfill({ json: envelope({
    idx: userIdx, shareToken, merchantName: 'Shop', title: 'Book', amountUsd: '4.50', paidAt: Date.now(),
    state: 'paid', methods: ['balance'], paidMethod: 'balance', paymentIdx: '03333333333333333', feeUsd: '0.00', returnUrl,
  }) }));
  await page.evaluate(token => { location.hash = '/checkout/' + token; }, shareToken);
  await page.getByRole('button', { name: /Return to merchant/ }).click();
  const site = page.getByRole('link', { name: 'Continue to shop.example' });
  await expect(site).toHaveAttribute('href', returnUrl);
  expect(events).toEqual([]);
  await site.click();
  await expect.poll(() => events).toEqual([['web_app_open_link', { url: returnUrl }]]);
  await expect(page).toHaveURL(base + '/#/checkout/' + shareToken);
});

test('merchant balance checkout shows zero fee, requires available USD and recovers a lost reply by reading', async ({ page }) => {
  await fixture(page);
  const shareToken = '0123456789abcdef0123456789abcdef';
  const order = { idx: '02222222222222222', shareToken, merchantName: 'Paper Shop', title: 'Sketchbook',
    amountUsd: '25.00', methods: ['balance'], expiresAt: Date.now() + 900000, state: 'open', balancePaymentAvailable: true, paymentIdx: '', paidAt: 0 };
  let writes = 0;
  await page.route('**/api/v1/user/merchant-checkout', route => route.fulfill({ json: envelope(order) }));
  await page.route('**/api/v1/user/merchant-checkout/pay-balance', route => {
    expect(route.request().postDataJSON()).toEqual({ shareToken, orderIdx: order.idx, amountUsd: '25.00' });
    writes++;
    Object.assign(order, { state: 'paid', balancePaymentAvailable: false, paymentIdx: '03333333333333333', paidMethod: 'balance', feeUsd: '0.00', paidAt: Date.now() });
    return route.abort();
  });
  await page.goto(base + '/#/checkout/' + shareToken);
  const confirm = page.getByRole('button', { name: 'Confirm payment', exact: true });
  await expect(page.locator('.review-facts').getByText('0.00 USD', { exact: true })).toBeVisible();
  await page.screenshot({ path: `test-results/review-shop-${test.info().project.name}.png`, fullPage: true });
  await expect(page.locator('.checkout-summary')).toContainText(order.idx);
  await expect(page.getByRole('alert')).toContainText('Insufficient balance');
  await expect(confirm).toBeDisabled();
  await page.route('**/api/v1/user/accounts', route => route.fulfill({ json: envelope({ accounts: [
    { kind: 'usd_balance', unit: 'USD', balance: '25.00', heldBalance: '1.00', totalBalance: '26.00' },
    { kind: 'reward_usd', unit: 'USD', balance: '0.00', heldBalance: '0.00', totalBalance: '0.00' },
    { kind: 'task_points', unit: 'POINT', balance: '0', heldBalance: '0', totalBalance: '0' },
  ] }) }));
  let merchantPaymentRestricted = true;
  await page.route('**/api/v1/user/transfer-policy', route => route.fulfill({ json: envelope({
    ...policy, merchantPaymentRestricted, transferRestricted: !merchantPaymentRestricted,
  }) }));
  await page.getByRole('button', { name: 'Check order status' }).click();
  await expect(page.getByRole('alert')).toContainText('New transactions of this type are restricted');
  await expect(confirm).toBeDisabled();
  merchantPaymentRestricted = false;
  await page.getByRole('button', { name: 'Check order status' }).click();
  await expect(confirm).toBeEnabled();
  expect(writes).toBe(0);
  await confirm.click();
  await expect(page.getByText('Check the order status before confirming again.')).toBeVisible();
  await expect(confirm).toHaveCount(0);
  await page.getByRole('button', { name: 'Check order status' }).click();
  await expect(page.getByText('Order paid', { exact: true })).toBeVisible();
  await expect(page.getByText('Payment ID · 03333333333333333', { exact: false })).toBeVisible();
  await page.reload();
  await expect(page.getByText('Order paid', { exact: true })).toBeVisible();
  await page.route('**/api/v1/user/account-entries?*', route => route.fulfill({ json: envelope({ entries: [{
    idx: '04444444444444444', voucherIdx: '05555555555555555', businessType: 'payment', businessIdx: order.paymentIdx,
    merchantOrderToken: shareToken, action: 'post', kind: 'usd_balance', unit: 'USD', direction: 'out', amount: '25.00',
    balanceAfter: '0.00', balancePart: 'available', activity: 'posted', createdAt: new Date(order.paidAt).toISOString(),
  }], nextCursor: '' }) }));
  await page.getByRole('link', { name: 'View USD statement' }).click();
  await page.getByRole('link', { name: order.paymentIdx }).click();
  await expect(page.getByText('Order paid', { exact: true })).toBeVisible();
  expect(writes).toBe(1);
});

test('unconfirmed payment keeps its recipient and request through slow and mismatched lookups', async ({ page }) => {
  await fixture(page);
  let writes = 0, reads = 0;
  let finish!: () => void;
  const wait = new Promise<void>(resolve => { finish = resolve; });
  const key = 'original_only_0123456789';
  await page.addInitScript(({ owner, key, recipientIdx }) => {
    localStorage.setItem('dexwallet:user:pending-transfer:dexwallet_test:' + owner,
      JSON.stringify({ requestKey: key, amount: '10.00', recipientIdx }));
  }, { owner: userIdx, key, recipientIdx });
  await page.route('**/api/v1/user/transfers', route => { writes++; return route.abort(); });
  await page.route('**/api/v1/user/transfers/by-request/*', async route => {
    expect(route.request().url()).toMatch(new RegExp('/' + key + '$'));
    reads++;
    if (reads === 1) {
      await wait;
      return route.fulfill({ status: 503, json: { code: 'SERVICE_UNAVAILABLE', message: 'later', traceId: 'test' } });
    }
    return route.fulfill({ json: envelope(reads === 2 ? { ...result, amount: '1.00' } : result) });
  });
  await page.route('**/api/v1/user/business-records?*', route => route.fulfill({ json: envelope({ items: [], nextCursor: '' }) }));
  await page.goto(base + '/#/records?view=payments');
  await page.getByRole('link', { name: 'View details' }).click();
  await expect(page.getByRole('button', { name: 'Checking…' })).toBeDisabled();
  const facts = page.locator('.result-facts');
  await expect(facts).toContainText(recipientIdx);
  await expect(facts).toContainText(key);
  await expect(page.locator('.result-summary')).toContainText('10.00 USD');
  finish();
  await expect(page.getByRole('alert')).toContainText('Unable to check');
  await expect(page.getByRole('button', { name: 'Review original payment' })).toHaveCount(0);
  await expect(facts).not.toContainText('0.00 USD');
  await page.getByRole('button', { name: 'Check original payment' }).click();
  await expect(page.getByRole('alert')).toContainText('Unable to check');
  await expect(facts).toContainText(key);
  await page.getByRole('button', { name: 'View details' }).click();
  await page.getByRole('button', { name: 'Transaction information' }).click();
  const panel = page.getByRole('dialog');
  await expect(panel).toContainText(key);
  await expect(panel.getByRole('link')).toHaveCount(0);
  await panel.getByRole('button', { name: 'Close' }).click();
  await page.getByRole('button', { name: 'Check original payment' }).click();
  await expect(page.locator('.result-summary')).toContainText('Transfer completed');
  await expect(facts).toContainText(result.idx);
  expect(writes).toBe(0);
  expect(reads).toBe(3);
});

test('confirmed payment, business reference, history and help stay on the same transfer', async ({ page }) => {
  await fixture(page);
  await page.addInitScript(() => Object.defineProperty(navigator, 'clipboard', {
    value: { writeText(value: string) { sessionStorage.setItem('copied', value); } },
  }));
  await page.route('**/api/v1/user/transfers', route => route.fulfill({ json: envelope(result) }));
  await page.route('**/api/v1/user/transfers/' + result.idx, route => route.fulfill({ json: envelope(result) }));
  await page.route('**/api/v1/user/business-records?*', route => {
    expect(new URL(route.request().url()).searchParams.get('scope')).toBe('payments');
    return route.fulfill({ json: envelope({ items: [{ businessType: 'transfer', businessIdx: result.idx,
      status: result.status, createdAt: result.createdAt, amountUsd: result.amount }], nextCursor: '' }) });
  });
  await review(page);
  await page.getByRole('button', { name: 'Confirm payment', exact: true }).click();
  await expect(page.locator('.result-summary')).toContainText('Transfer completed');
  await expect(page.locator('.result-facts')).toContainText('0.00 USD');
  await page.screenshot({ path: `test-results/result-transfer-${test.info().project.name}.png` });
  await page.getByRole('button', { name: 'View details' }).click();
  await page.getByRole('button', { name: 'Transaction information' }).click();
  const panel = page.getByRole('dialog');
  await expect(panel).toContainText(result.idx);
  await page.screenshot({ path: `test-results/result-info-${test.info().project.name}.png` });
  await panel.getByRole('button', { name: 'Copy Business ID' }).click();
  expect(await page.evaluate(() => sessionStorage.getItem('copied'))).toBe(result.idx);
  await panel.getByRole('button', { name: 'Close' }).click();
  const back = page.getByRole('button', { name: 'Back', exact: true });
  await back.click();
  await expect(page.getByRole('heading', { name: 'Payment result' })).toBeVisible();
  await back.click();
  await expect(page).toHaveURL(base + '/#/records?view=payments');
  const record = page.getByRole('link', { name: result.idx });
  await expect(record).toBeVisible();
  await page.screenshot({ path: `test-results/result-history-${test.info().project.name}.png` });
  await record.click();
  await expect(page.locator('.result-facts')).toContainText(recipientIdx);
  await page.getByRole('link', { name: 'Help and feedback' }).click();
  await expect(page.getByLabel('Feedback draft')).toHaveValue('Business ID · ' + result.idx + '\n');
  expect(page.url()).not.toContain(result.idx);
});

test('a definite rejection shows the requested amount without inventing a posted payment', async ({ page }) => {
  await fixture(page);
  await page.route('**/api/v1/user/transfers', route => route.fulfill({
    status: 422, json: { code: 'INSUFFICIENT_BALANCE', message: 'insufficient', traceId: 'test' },
  }));
  await review(page);
  await page.getByRole('button', { name: 'Confirm payment', exact: true }).click();
  await expect(page.locator('.result-summary')).toContainText('Your balance was not debited');
  await expect(page.locator('.result-summary')).toContainText('10.00 USD');
  await expect(page.locator('.result-facts')).toContainText('Request ID');
  await expect(page.getByText('Business ID')).toHaveCount(0);
  expect(await page.evaluate(idx => localStorage.getItem('dexwallet:user:pending-transfer:dexwallet_test:' + idx), userIdx)).toBeNull();
});
