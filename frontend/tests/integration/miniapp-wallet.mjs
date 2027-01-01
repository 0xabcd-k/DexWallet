// Started by TestProductSessionHTTP with an isolated database and signed launches for two test users.
import { readFileSync } from 'node:fs';
import { chromium, expect } from '@playwright/test';

const { origin, payer, receiver, reopen, profile } = JSON.parse(readFileSync(0, 'utf8'));
const contexts = new Set();
const api = origin + '/api/v1/user';
const link = (page, name) => page.getByRole('link', { name, exact: true });
const button = (page, name) => page.getByRole('button', { name, exact: true });

async function openBrowser(directory) {
  const context = await chromium.launchPersistentContext(directory, {
    viewport: { width: 390, height: 844 }, locale: 'en-US', reducedMotion: 'reduce',
  });
  contexts.add(context);
  context.once('close', () => contexts.delete(context));
  context.setDefaultTimeout(8000);
  return context.pages()[0];
}

function miniAppUrl(initData) {
  return origin + '/#' + new URLSearchParams({
    tgWebAppData: initData, tgWebAppVersion: '8.0', tgWebAppPlatform: 'web', tgWebAppThemeParams: '{}',
  });
}

async function launch(initData, directory = '') {
  const page = await openBrowser(directory);
  const [response] = await Promise.all([
    page.waitForResponse(api + '/auth/telegram/login'), page.goto(miniAppUrl(initData)),
  ]);
  expect(response.status()).toBe(200);
  const { data: { userIdx, accessToken } } = await response.json();
  await expect(link(page, 'USD balance')).toBeVisible();
  return { page, userIdx, accessToken };
}

async function earnUSD(page) {
  for (const name of ['Mini welcome', 'Mini progress']) {
    await link(page, 'Tasks').click();
    const row = page.getByRole('article').filter({ has: link(page, name) });
    await row.getByRole('link', { name: 'Start task' }).click();
    await button(page, 'Go').click();
    await button(page.getByRole('dialog', { name }), 'Open Telegram to start').click();
    await button(page, 'Check membership').click();
    await button(page, 'Check and claim rewards').click();
    await expect(page.getByRole('heading', { name: 'Task completed and rewards settled' })).toBeVisible();
    await link(page, 'Go to home').click();
  }

  await link(page, 'Tasks').click();
  await link(page, 'Rewards').click();
  const rewards = page.getByRole('region', { name: 'Withdrawable rewards' });
  await expect(rewards).toContainText('1.00 USD');
  await link(page, 'Points draw').click();
  await button(page, 'Draw once for 100 points').click();
  await button(page, 'Confirm draw').click();
  await expect(page.getByRole('region', { name: 'Fruit reels' })).toContainText('+$1.00');
  await link(page, 'Go to home').click();
  await link(page, 'Tasks').click();
  await link(page, 'Rewards').click();
  await expect(rewards).toContainText('2.00 USD');
  await button(page, 'Withdraw').click();
  await button(page, 'Max').click();
  await button(page, 'Next').click();
  const [submitted] = await Promise.all([
    page.waitForResponse(api + '/reward-transfers'), button(page.getByRole('dialog'), 'Confirm transfer').click(),
  ]);
  expect((await submitted.json()).data).toMatchObject({ status: 'completed', amount: '2.00', fee: '0.00' });
  await expect(page.getByRole('heading', { name: 'Transferred to USD balance' })).toBeVisible();
  await link(page, 'Go to home').click();
  await expect(link(page, 'USD balance')).toContainText('2.00 USD');
}

async function scanRecipient(page, payee) {
  const [issued] = await Promise.all([payee.page.waitForResponse(api + '/receive-code'), link(payee.page, 'Receive').click()]);
  const { data } = await issued.json();
  expect(data.user.idx).toBe(payee.userIdx);
  expect(data.telegramUrl).toMatch(/^https:\/\/t\.me\//);
  const qr = payee.page.getByRole('img', { name: 'Personal receive QR code' });
  const image = await qr.getAttribute('src');
  await link(page, 'Pay').click();
  const resolved = page.waitForRequest(api + '/transfer-targets/resolve');
  const upload = page.waitForEvent('filechooser');
  await button(page, 'Choose from photos').click();
  await (await upload).setFiles({
    name: 'receive.png', mimeType: 'image/png', buffer: Buffer.from(image.split(',')[1], 'base64'),
  });
  expect((await resolved).postDataJSON()).toEqual({ receiveCode: data.telegramUrl });
  await expect(page.getByLabel('Recipient ID')).toHaveValue(payee.userIdx);
  await page.getByLabel('Transfer amount (USD)').fill('1.25');
  await button(page, 'Continue').click();
  await expect(page.getByRole('heading', { name: 'Review payment' })).toBeVisible();
  await expect(page.getByRole('definition').filter({ hasText: '0.00 USD' })).toHaveCount(1);
}

// The browser sends one request. Duplicate its delivery at the transport boundary,
// wait for both real server replies, then discard the response to the browser.
async function payAndRecover(page, payee) {
  const deliveries = [];
  const writes = [];
  const lookups = [];
  function track(request) {
    if (request.url() === api + '/transfers' && request.method() === 'POST') writes.push(request.postDataJSON());
    if (request.url().startsWith(api + '/transfers/by-request/')) lookups.push(request.method() + ' ' + request.url());
  }
  page.on('request', track);
  await page.route(api + '/transfers', async route => {
    const replies = await Promise.all([route.fetch(), route.fetch()]);
    for (const reply of replies) deliveries.push(await reply.json());
    await route.abort('connectionreset');
  });
  await scanRecipient(page, payee);
  // The wallet fixture runs without Echo. Dismissing Help must leave the scanned payment intact.
  await button(page, 'Support').click();
  const chat = page.getByRole('dialog', { name: 'Customer support' });
  await expect(chat).toContainText('Chat is unavailable.');
  await page.goBack();
  await expect(chat).toHaveCount(0);
  const review = page.getByRole('region', { name: 'Review payment' });
  await expect(review).toContainText(payee.userIdx);
  await expect(review).toContainText('1.25 USD');
  expect(writes).toHaveLength(0);
  await button(page, 'Confirm payment').click();
  await expect(page.getByText('Payment awaiting confirmation')).toBeVisible();
  expect(writes).toHaveLength(1);
  expect(writes[0]).toMatchObject({ recipientIdx: payee.userIdx, amount: '1.25' });
  expect(deliveries).toHaveLength(2);
  for (const reply of deliveries) expect(reply.code).toBe('OK');
  const receipt = deliveries[0].data;
  expect(deliveries[1].data).toEqual(receipt);
  expect(receipt).toMatchObject({ direction: 'out', status: 'completed', fee: '0.00', amount: '1.25',
    counterparty: { idx: payee.userIdx } });

  const lookup = api + '/transfers/by-request/' + writes[0].requestKey;
  const denied = await payee.page.request.get(lookup, { headers: { Authorization: 'Bearer ' + payee.accessToken } });
  expect(denied.status()).toBe(404);
  expect((await denied.json()).code).toBe('NOT_FOUND');

  // Lose the first lookup as well. Restart Chromium with the same disk profile
  // and fresh launch data, without copying a token or a saved request key.
  await page.route(lookup, route => route.abort('internetdisconnected'), { times: 1 });
  await page.reload();
  await expect(page.getByText('Unable to check now. Try again later.')).toBeVisible();
  await page.context().close();

  const restarted = await openBrowser(profile);
  restarted.on('request', track);
  await restarted.goto(miniAppUrl(reopen));
  await expect(link(restarted, 'USD balance')).toContainText('0.75 USD');
  const [recovered] = await Promise.all([restarted.waitForResponse(lookup), link(restarted, 'Pay').click()]);
  expect((await recovered.json()).data).toEqual(receipt);
  await expect(restarted.getByText('Transfer completed')).toBeVisible();
  await expect(restarted.getByText(receipt.idx, { exact: true })).toBeVisible();
  await button(restarted, 'Back').click();
  await expect(link(restarted, receipt.idx)).toHaveCount(1);
  await expect(restarted.getByText('Payment awaiting confirmation')).toHaveCount(0);
  expect(lookups).toEqual(['GET ' + lookup, 'GET ' + lookup]);
  expect(writes).toHaveLength(1);
  return receipt.idx;
}

try {
  const sender = await launch(payer, profile);
  const payee = await launch(receiver);
  expect(sender.userIdx).not.toBe(payee.userIdx);
  await earnUSD(sender.page);
  const idx = await payAndRecover(sender.page, payee);
  await link(payee.page, 'View incoming payments').click();
  const entry = payee.page.getByRole('article').filter({ has: link(payee.page, idx) });
  await expect(entry).toHaveCount(1);
  await expect(entry).toContainText('+1.25 USD');
  await link(payee.page, idx).click();
  await expect(payee.page.getByRole('article')).toContainText(sender.userIdx);
  console.log('Two Telegram logins, two tasks, one draw, $2.00 to balance. QR payment recovered after duplicate delivery, response loss, failed lookup and browser restart.');
} finally {
  await Promise.all([...contexts].map(context => context.close()));
}
