// TransferRecoveryBrowser serves the same wallet from three successive API processes.
import { readFileSync } from 'node:fs';
import { chromium, expect } from '@playwright/test';

const { origin, first, second, sender, recipientA, recipientB } = JSON.parse(readFileSync(0, 'utf8'));
const browser = await chromium.launch();
const api = origin + '/api/v1/user';
const transfers = api + '/transfers';
const lookup = key => transfers + '/by-request/' + key;
const button = (page, name) => page.getByRole('button', { name, exact: true });

async function login(launch) {
  // Each device owns its browser storage. Both logins go through Telegram verification.
  const page = await browser.newPage({ viewport: { width: 390, height: 844 }, locale: 'en-US' });
  page.setDefaultTimeout(10000);
  const params = new URLSearchParams({
    tgWebAppData: launch, tgWebAppVersion: '8.0', tgWebAppPlatform: 'web', tgWebAppThemeParams: '{}',
  });
  const ready = page.waitForResponse(api + '/auth/telegram/login');
  await page.goto(origin + '/#' + params);
  const { data } = await (await ready).json();
  expect(data.userIdx).toBe(sender);
  await expect(page.getByRole('link', { name: 'USD balance' })).toContainText('20.00 USD');
  const writes = [];
  page.on('request', request => {
    if (request.method() === 'POST' && request.url() === transfers) writes.push(request.postDataJSON());
  });
  return { page, writes, headers: { Authorization: 'Bearer ' + data.accessToken } };
}

async function read(device, url) {
  const response = await device.page.request.get(url, { headers: device.headers });
  expect(response.status()).toBe(200);
  return (await response.json()).data;
}

async function checkBalance(device, expected) {
  const { accounts } = await read(device, api + '/accounts');
  expect(accounts.find(a => a.kind === 'usd_balance')).toMatchObject({ balance: expected, totalBalance: expected, heldBalance: '0.00' });
}

async function review(page, target, amount) {
  await page.getByLabel('Recipient ID', { exact: true }).fill(target);
  await page.getByLabel('Transfer amount (USD)').fill(amount);
  await button(page, 'Continue').click();
  await expect(page.getByRole('region', { name: 'Review payment' })).toContainText(target);
  await expect(button(page, 'Confirm payment')).toBeEnabled();
}

async function confirmAndLoseConnection(page) {
  const failed = page.waitForEvent('requestfailed', request => request.url() === transfers && request.method() === 'POST');
  await button(page, 'Confirm payment').click();
  await failed;
  await expect(page.getByText('Payment awaiting confirmation')).toBeVisible();
}

async function restartRecovery(a, b) {
  const { page, writes } = a;
  await page.getByRole('link', { name: 'Pay', exact: true }).click();
  await button(page, 'Manual entry').click();
  await review(page, recipientA, '5.00');
  await confirmAndLoseConnection(page);
  expect(writes).toHaveLength(1);
  const original = writes[0];
  expect(original).toMatchObject({ recipientIdx: recipientA, amount: '5.00' });
  const url = lookup(original.requestKey);

  // The first process exited after writing inside the transaction, before COMMIT.
  const missing = page.waitForResponse(url);
  await page.reload();
  const absent = await missing;
  expect(absent.status()).toBe(404);
  expect((await absent.json()).code).toBe('NOT_FOUND');
  await expect(page.getByText('The original result is unconfirmed.', { exact: false })).toBeVisible();
  await checkBalance(b, '20.00');
  expect(writes).toHaveLength(1);
  await button(page, 'Review original payment').click();
  const reviewPage = page.getByRole('region', { name: 'Review payment' });
  await expect(reviewPage).toContainText(recipientA);
  await expect(reviewPage).toContainText('5.00 USD');

  // The second process commits the original request, then exits before replying.
  await confirmAndLoseConnection(page);
  expect(writes).toEqual([original, original]);
  const receipt = await read(b, url);
  expect(receipt).toMatchObject({ amount: '5.00', fee: '0.00', status: 'completed', counterparty: { idx: recipientA } });
  await checkBalance(b, '15.00');
  const recovered = page.waitForResponse(url);
  await page.reload();
  expect((await (await recovered).json()).data).toEqual(receipt);
  await expect(page.getByText('Transfer completed')).toBeVisible();
  await expect(page.getByText(receipt.idx, { exact: true })).toBeVisible();
  expect(writes).toHaveLength(2);
  expect(b.writes).toHaveLength(0);

  // Deliver the same request again from the other session after the restart.
  const replay = await b.page.request.post(transfers, { headers: b.headers, data: original });
  expect(replay.status()).toBe(200);
  expect((await replay.json()).data).toEqual(receipt);
  const changed = await b.page.request.post(transfers, { headers: b.headers, data: { ...original, recipientIdx: recipientB } });
  expect(changed.status()).toBe(409);
  expect((await changed.json()).code).toBe('TRANSFER_REQUEST_CONFLICT');
  await checkBalance(b, '15.00');
  console.log('Before commit: no order, $20.00 intact. Explicit retry reused the key. After commit: both devices found the same $5.00 receipt.');
}

// Hold each request at the browser boundary until both devices have confirmed.
// Neither request gets a synthetic response or reads the other's result first.
async function racePayments(a, b) {
  await button(a.page, 'Make another transfer').click();
  await b.page.getByRole('link', { name: 'Pay', exact: true }).click();
  await button(b.page, 'Manual entry').click();
  await Promise.all([review(a.page, recipientA, '10.00'), review(b.page, recipientB, '10.00')]);
  const devices = [a, b];
  const gate = Promise.withResolvers();
  let arrivals = 0;
  for (const { page } of devices) {
    await page.route(transfers, async route => {
      if (++arrivals === devices.length) gate.resolve();
      await gate.promise;
      await route.continue();
    }, { times: 1 });
  }
  const replies = await Promise.all(devices.map(async ({ page }) => {
    const response = page.waitForResponse(transfers);
    await button(page, 'Confirm payment').click();
    return response;
  }));
  expect(replies.map(r => r.status()).sort()).toEqual([200, 422]);
  const winner = replies.findIndex(r => r.ok());
  const loser = 1 - winner;
  const { data: paid } = await replies[winner].json();
  expect(paid).toMatchObject({ amount: '10.00', fee: '0.00', status: 'completed', counterparty: { idx: [recipientA, recipientB][winner] } });
  expect((await replies[loser].json()).code).toBe('INSUFFICIENT_BALANCE');
  await expect(devices[winner].page.getByText('Transfer completed')).toBeVisible();
  await expect(devices[loser].page.getByText('Your balance was not debited', { exact: false })).toBeVisible();
  expect(a.writes).toHaveLength(3);
  expect(b.writes).toHaveLength(1);
  const keys = devices.map(d => d.writes.at(-1).requestKey);
  expect(new Set([a.writes[0].requestKey, ...keys]).size).toBe(3);
  expect(await read(devices[loser], lookup(keys[winner]))).toEqual(paid);
  const absent = await a.page.request.get(lookup(keys[loser]), { headers: a.headers });
  expect(absent.status()).toBe(404);
  expect((await absent.json()).code).toBe('NOT_FOUND');
  await Promise.all(devices.map(d => checkBalance(d, '5.00')));
  console.log('Two independent $10.00 confirmations against $15.00: one paid, one rejected with no order. Both devices see $5.00.');
}

try {
  const [a, b] = await Promise.all([login(first), login(second)]);
  await restartRecovery(a, b);
  await racePayments(a, b);
} finally {
  await browser.close();
}
