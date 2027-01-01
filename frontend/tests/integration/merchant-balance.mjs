// Opt-in TestBackofficeHTTP. All three builds use the same isolated HTTP API.
import { readFileSync } from 'node:fs';
import { chromium, expect } from '@playwright/test';

const { origin, launch, orderNo, merchantOrigin, adminOrigin, merchant, admin } = JSON.parse(readFileSync(0, 'utf8'));
const browser = await chromium.launch();
const amount = '12.50';
const privateNote = 'Merchant only';
const checkout = origin + '/api/v1/user/merchant-checkout';
const orders = merchantOrigin + '/api/v1/merchant/orders';
const button = (page, name) => page.getByRole('button', { name, exact: true });
const link = (page, name) => page.getByRole('link', { name, exact: true });

async function office(realm, site, token) {
  const page = await browser.newPage({ locale: 'en-US', storageState: {
    cookies: [], origins: [{ origin: site, localStorage: [{ name: 'dexwallet:' + realm + ':session',
      value: JSON.stringify({ generation: 'browser-test', token }) }] }],
  } });
  page.setDefaultTimeout(10000);
  return page;
}

async function data(response) {
  expect(response.status()).toBe(200);
  const result = await response.json();
  expect(result.code).toBe('OK');
  return result.data;
}

async function submit(page, url, name) {
  const [response] = await Promise.all([
    page.waitForResponse(r => r.url() === url && r.request().method() === 'POST'),
    button(page, name).click(),
  ]);
  return data(response);
}

async function createOrder(shop) {
  await shop.goto(merchantOrigin + '/overview');
  await link(shop, 'Create payment order').click();
  await shop.getByLabel('Merchant order number').fill(orderNo);
  await shop.getByLabel('Item title').fill('Mini App purchase');
  await shop.getByLabel('Order amount (USD)').fill(amount);
  await shop.getByLabel('Internal merchant note').fill(privateNote);
  const order = await submit(shop, orders, 'Create payment order');
  expect(order).toMatchObject({ orderNo, amountUsd: amount, methods: ['balance'], state: 'open', note: privateNote });
  await expect(link(shop, 'Open checkout')).toHaveAttribute('href', order.payUrl);
  const download = shop.waitForEvent('download');
  await button(shop, 'Save QR code').click();
  return { order, file: await (await download).path() };
}

async function openOrder(payer, order, file) {
  const params = new URLSearchParams({
    tgWebAppData: launch, tgWebAppVersion: '8.0', tgWebAppPlatform: 'web', tgWebAppThemeParams: '{}',
  });
  const login = payer.waitForResponse(origin + '/api/v1/user/auth/telegram/login');
  await payer.goto(origin + '/#' + params);
  const { accessToken } = await data(await login);
  await link(payer, 'Pay').click();
  const chooser = payer.waitForEvent('filechooser');
  await button(payer, 'Choose from photos').click();
  const read = payer.waitForResponse(checkout);
  await (await chooser).setFiles({ name: orderNo + '.png', mimeType: 'image/png', buffer: readFileSync(file) });
  const response = await read;
  expect(response.request().postDataJSON().code).toBe(order.payUrl);
  const row = await data(response);
  expect(row).toMatchObject({ idx: order.idx, amountUsd: amount, state: 'open', balancePaymentAvailable: true });
  await expect(payer.getByText(order.title, { exact: true })).toBeVisible();
  expect(JSON.stringify(row)).not.toContain(privateNote);
  await expect(payer.getByText(privateNote)).toHaveCount(0);
  await expect(payer.getByText(amount + ' USD', { exact: true }).first()).toBeVisible();
  await expect(button(payer, 'Confirm payment')).toBeEnabled();
  return { accessToken, shareToken: row.shareToken };
}

// Deliver one UI submission twice, wait for both real transactions and lose
// the receipt. Recovery must query the same order without another payment.
async function pay(payer, order, shareToken) {
  const receipts = [];
  await payer.route(checkout + '/pay-balance', async route => {
    const replies = await Promise.all([route.fetch(), route.fetch()]);
    receipts.push(...replies);
    await route.abort('connectionreset');
  });
  await button(payer, 'Confirm payment').click();
  await expect(payer.getByText('Check the order status before confirming again.')).toBeVisible();
  await expect(button(payer, 'Confirm payment')).toHaveCount(0);
  expect(receipts).toHaveLength(2);
  const payments = await Promise.all(receipts.map(data));
  const paymentIdx = payments[0].paymentIdx;
  expect(paymentIdx).toBeTruthy();
  const paid = { idx: order.idx, state: 'paid', paymentIdx, shareToken, amountUsd: amount, paidMethod: 'balance', feeUsd: '0.00' };
  for (const receipt of payments) expect(receipt).toMatchObject(paid);
  const restored = await submit(payer, checkout, 'Check order status');
  expect(restored).toMatchObject(paid);
  await expect(payer.getByText('Order paid', { exact: true })).toBeVisible();
  await expect(payer.getByText('Payment ID · ' + paymentIdx)).toBeVisible();
  return paymentIdx;
}

async function requestRefund(shop, paymentIdx) {
  await shop.reload();
  await expect(button(shop, 'Request full refund')).toBeDisabled();
  await shop.getByLabel('Refund reason').fill('Duplicate purchase');
  await button(shop, 'Request full refund').click();
  const order = await submit(shop, orders + '/' + orderNo + '/refund', 'Submit refund request');
  expect(order).toMatchObject({ orderNo, paymentIdx, refundAmountUsd: amount, refundState: 'pending', refundAttempt: 1 });
  expect(order.refundIdx).toBeTruthy();
  await expect(shop.getByText('Pending review', { exact: true })).toBeVisible();
  return order.refundIdx;
}

async function approve(reviewer, refundIdx) {
  await reviewer.goto(adminOrigin + '/balance-refunds?focusIdx=' + refundIdx);
  await expect(reviewer.getByRole('cell', { name: orderNo })).toBeVisible();
  await reviewer.getByLabel('Decision reason').fill('Checked original payment');
  await button(reviewer, 'Approve refund').click();
  const endpoint = adminOrigin + '/api/v1/admin/balance-refunds/' + refundIdx + '/review';
  // Repeat the same decision at the transport boundary, with a single click.
  let repeated;
  await reviewer.route(endpoint, async route => {
    const [first, second] = await Promise.all([route.fetch(), route.fetch()]);
    repeated = second;
    await route.fulfill({ response: first });
  });
  const result = await submit(reviewer, endpoint, 'Confirm decision');
  expect(result).toMatchObject({ idx: refundIdx, state: 'refunded', amountUsd: amount });
  expect(await data(repeated)).toEqual(result);
  await expect(reviewer.getByText('Refunded', { exact: true })).toBeVisible();
}

async function read(page, url, token) {
  return data(await page.request.get(url, { headers: { Authorization: 'Bearer ' + token } }));
}

async function checkStatements(shop, payer, accessToken, paymentIdx, refundIdx, shareToken) {
  const statement = await read(shop, merchantOrigin + '/api/v1/merchant/fund-statement?orderNo=' + orderNo, merchant);
  expect(statement.state).toBe('ready');
  expect(statement.items).toMatchObject([
    { kind: 'refund_debit', referenceIdx: refundIdx, payableDeltaUsd: '-' + amount, refundHeldDeltaUsd: '-' + amount, availableDeltaUsd: '0.00' },
    { kind: 'refund_hold', referenceIdx: refundIdx, payableDeltaUsd: '0.00', refundHeldDeltaUsd: amount, availableDeltaUsd: '-' + amount },
    { kind: 'payment', referenceIdx: paymentIdx, payableDeltaUsd: amount, refundHeldDeltaUsd: '0.00', availableDeltaUsd: amount },
  ]);
  const { entries } = await read(payer, origin + '/api/v1/user/account-entries?kind=usd_balance', accessToken);
  expect(entries.filter(e => e.merchantOrderToken === shareToken)).toMatchObject([
    { businessType: 'merchant_refund', businessIdx: refundIdx, direction: 'in', amount, balanceAfter: '20.00' },
    { businessType: 'payment', businessIdx: paymentIdx, direction: 'out', amount, balanceAfter: '7.50' },
  ]);
}

async function balances(payer, token, shop, reviewer) {
  const [account, funds, report] = await Promise.all([
    read(payer, origin + '/api/v1/user/accounts', token),
    read(shop, merchantOrigin + '/api/v1/merchant/funds', merchant),
    read(reviewer, adminOrigin + '/api/v1/admin/reconciliation', admin),
  ]);
  expect(report).toMatchObject({ user: 0, merchant: 0, document: 0, voucher: 0, items: [] });
  const usd = account.accounts.find(a => a.kind === 'usd_balance');
  expect(usd.heldBalance).toBe('0.00');
  return { balance: usd.balance, payable: funds.payableUsd, available: funds.availableUsd, held: funds.refundHeldUsd,
    allUsers: report.availableUsd, allMerchants: report.payableUsd, allHeld: report.refundHeldUsd };
}

// The fixture also races a different order against closure. Compare with its
// settled starting totals instead of assuming that the merchant starts empty.
const cents = value => BigInt(value.replace('.', ''));
function checkPayment(before, current, pending) {
  expect(current.balance).toBe('7.50');
  const paid = cents(amount);
  const held = pending ? paid : 0n;
  const changes = { payable: paid, allMerchants: paid, allUsers: -paid, held, allHeld: held, available: paid - held };
  for (const [key, change] of Object.entries(changes)) {
    expect(cents(current[key]) - cents(before[key]), key).toBe(change);
  }
}

try {
  const shop = await office('merchant', merchantOrigin, merchant);
  const reviewer = await office('admin', adminOrigin, admin);
  const payer = await browser.newPage({ locale: 'en-US', viewport: { width: 390, height: 844 } });
  payer.setDefaultTimeout(10000);
  const writes = [];
  payer.on('request', r => {
    if (r.method() === 'POST' && r.url() === checkout + '/pay-balance') writes.push(r.postDataJSON());
  });
  const { order, file } = await createOrder(shop);
  const { accessToken, shareToken } = await openOrder(payer, order, file);
  const snapshot = () => balances(payer, accessToken, shop, reviewer);
  const before = await snapshot();
  expect(before.balance).toBe('20.00');
  expect(writes).toHaveLength(0);
  const paymentIdx = await pay(payer, order, shareToken);
  checkPayment(before, await snapshot(), false);
  const refundIdx = await requestRefund(shop, paymentIdx);
  checkPayment(before, await snapshot(), true);
  const pending = await submit(payer, checkout, 'Check order status');
  expect(pending).toMatchObject({ paymentIdx, refundIdx, refundState: 'pending', refundAmountUsd: amount });
  await expect(payer.getByText('Refund under review · 12.50 USD')).toBeVisible();
  await approve(reviewer, refundIdx);
  expect(await snapshot()).toEqual(before);
  await checkStatements(shop, payer, accessToken, paymentIdx, refundIdx, shareToken);
  await shop.reload();
  await expect(shop.getByText('Refunded', { exact: true })).toBeVisible();
  await expect(button(shop, 'Request full refund')).toHaveCount(0);
  const refreshed = await submit(payer, checkout, 'Check order status');
  expect(refreshed).toMatchObject({ paymentIdx, refundIdx, refundState: 'refunded', refundAmountUsd: amount });
  await expect(payer.getByText('Returned to your USD balance with no fee · 12.50 USD')).toBeVisible();
  await link(payer, 'View USD statement').click();
  await expect(payer.getByText('Merchant refund', { exact: true }).first()).toBeVisible();
  await link(payer, refundIdx).click();
  await expect(payer.getByText('Order paid', { exact: true })).toBeVisible();
  expect(writes).toEqual([{ orderIdx: order.idx, amountUsd: amount, shareToken }]);
  console.log('Scanned merchant QR, duplicate payment delivery, lost receipt and read-only recovery, refund hold, duplicate approval, both statements and four reconciliation snapshots passed.');
} finally {
  await browser.close();
}
