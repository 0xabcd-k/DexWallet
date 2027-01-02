// Runs only against a dedicated Android emulator and the isolated Go HTTP fixture.
import { execFileSync } from 'node:child_process';
import { readFileSync } from 'node:fs';
import { setTimeout as delay } from 'node:timers/promises';
import { _android, chromium, expect } from '@playwright/test';

const { serial, origin, launch, email, mailbox, resendMs, sender, recipientA, recipientB } = JSON.parse(readFileSync(0, 'utf8'));
const pkg = 'com.dexwallet.app';
const apk = 'apps/mobile/android/app/build/outputs/apk/debug/app-debug.apk';
const apiPort = 'tcp:18889';
const adb = (...args) => execFileSync('adb', ['-s', serial, ...args], { encoding: 'utf8', timeout: 30000 }).trim();
const link = (page, name) => page.getByRole('link', { name, exact: true });
const button = (page, name) => page.getByRole('button', { name, exact: true });
const balance = (page, amount) => expect(link(page, 'USD balance')).toContainText(amount + ' USD', { timeout: 12000 });

async function openApp(device) {
  adb('shell', 'am', 'start', '-W', '-n', pkg + '/.MainActivity');
  // Playwright may still know the stopped process's WebView on cold start.
  const pid = adb('shell', 'pidof', pkg);
  const view = await device.webView({ socketName: 'webview_devtools_remote_' + pid }, { timeout: 15000 });
  const page = await view.page();
  page.setDefaultTimeout(12000);
  await page.waitForURL('https://localhost/#/wallet');
  return page;
}

async function verifyEmail(page, bind) {
  await page.getByLabel('Email', { exact: true }).fill(email);
  const path = bind ? 'identities/email/' : 'auth/email/';
  const sent = page.waitForResponse('**/v1/user/' + path + 'code');
  await button(page, 'Send code').click();
  expect((await sent).status()).toBe(200);
  const delivered = Date.now();
  await page.getByLabel('Verification code', { exact: true }).fill(readFileSync(mailbox, 'utf8'));
  const verified = page.waitForResponse('**/v1/user/' + path + (bind ? 'verify' : 'login'));
  await button(page, bind ? 'Verify and link' : 'Sign in').click();
  const response = await verified;
  expect(response.status()).toBe(200);
  expect((await response.json()).data.userIdx).toBe(sender);
  return delivered;
}

async function signIn(mini, device) {
  const params = new URLSearchParams({
    tgWebAppData: launch, tgWebAppVersion: '8.0', tgWebAppPlatform: 'web', tgWebAppThemeParams: '{}',
  });
  const loggedIn = mini.waitForResponse('**/v1/user/auth/telegram/login');
  await mini.goto(origin + '/#' + params);
  expect((await (await loggedIn).json()).data.userIdx).toBe(sender);
  await balance(mini, '20.00');
  await link(mini, 'Settings').click();
  await button(mini, 'Link').click();
  const sent = await verifyEmail(mini, true);
  await expect(mini.getByText(email, { exact: true })).toBeVisible();
  await link(mini, 'Go to home').click();
  await balance(mini, '20.00');

  const app = await openApp(device);
  await link(app, 'Sign in').click();
  // Linking and login share the server's per-address resend interval.
  await delay(Math.max(0, sent + Number(resendMs) - Date.now()));
  await verifyEmail(app, false);
  await balance(app, '20.00');
  await expect(link(app, 'On-chain assets')).toBeVisible();
  await expect(link(mini, 'On-chain assets')).toHaveCount(0);
  console.log('Telegram login, first email link and Android email login resolved to the same user with $20.00.');
  return app;
}

async function pay(page, recipient, amount) {
  await link(page, 'Pay').click();
  await button(page, 'Manual entry').click();
  await page.getByLabel('Recipient ID', { exact: true }).fill(recipient);
  await page.getByLabel('Transfer amount (USD)').fill(amount);
  await button(page, 'Continue').click();
  await expect(page.getByRole('region', { name: 'Review payment' })).toContainText(recipient);
  await button(page, 'Confirm payment').click();
  await expect(page.getByText('Payment awaiting confirmation')).toBeVisible();
}

// Discover the receipt from the other client's activity, without transferring
// the payer's local pending request or passing its request key to this client.
async function findReceipt(page, recipient, amount, remaining) {
  await link(page, 'USD balance').click();
  await expect(page.getByRole('region', { name: 'USD balance' })).toContainText(remaining + ' USD');
  const row = page.getByRole('article').filter({ hasText: '−' + amount + ' USD' });
  await expect(row).toHaveCount(1);
  const opened = page.waitForResponse('**/v1/user/transfers/*');
  await row.getByRole('link').click();
  const receipt = (await (await opened).json()).data;
  expect(receipt).toMatchObject({
    direction: 'out', status: 'completed', amount, fee: '0.00', counterparty: { idx: recipient },
  });
  await expect(page.getByRole('article')).toContainText(receipt.idx);
  await link(page, 'Go to home').click();
  await balance(page, remaining);
  return receipt;
}

async function recover(page, receipt, remaining, reopen) {
  const lookup = page.waitForResponse('**/v1/user/transfers/by-request/*');
  if (reopen) {
    await balance(page, remaining);
    await link(page, 'Pay').click();
  } else {
    await page.reload();
  }
  const response = await lookup;
  expect(response.request().method()).toBe('GET');
  expect((await response.json()).data).toEqual(receipt);
  await expect(page.getByText('Transfer completed')).toBeVisible();
  await expect(page.getByText(receipt.idx, { exact: true })).toBeVisible();
  await button(page, 'Back').click();
  await expect(link(page, receipt.idx)).toHaveCount(1);
  await link(page, 'Go to home').click();
  await balance(page, remaining);
  await expect(link(page, receipt.idx)).toHaveCount(1);
}

async function run(device) {
  const browser = await chromium.launch();
  try {
    const mini = await browser.newPage({ viewport: { width: 390, height: 844 }, locale: 'en-US' });
    mini.setDefaultTimeout(12000);
    const app = await signIn(mini, device);
    await pay(mini, recipientA, '5.00');
    const first = await findReceipt(app, recipientA, '5.00', '15.00');
    await recover(mini, first, '15.00', false);
    console.log('Android found the Mini App payment. Reloading Mini App recovered the same $5.00 receipt.');

    await pay(app, recipientB, '10.00');
    adb('shell', 'am', 'force-stop', pkg);
    const second = await findReceipt(mini, recipientB, '10.00', '5.00');
    expect(second.idx).not.toBe(first.idx);
    await recover(await openApp(device), second, '5.00', true);
    await expect(link(mini, first.idx)).toHaveCount(1);
    await expect(link(mini, second.idx)).toHaveCount(1);
    console.log('Mini App found the Android payment. Cold start restored the same $10.00 receipt. Both balances are $5.00.');
  } finally {
    await browser.close();
  }
}

if (!/^emulator-\d+$/.test(serial) || adb('shell', 'getprop', 'sys.boot_completed') !== '1') {
  throw new Error('Select a booted, dedicated Android emulator');
}
if (adb('shell', 'pm', 'list', 'packages', pkg).split(/\s+/).includes('package:' + pkg)) {
  throw new Error('Use an empty test emulator. The existing DexWallet installation must be preserved.');
}
adb('reverse', '--no-rebind', apiPort, 'tcp:' + new URL(origin).port);
try {
  adb('install', apk);
  try {
    const devices = await _android.devices({ omitDriverInstall: true });
    try {
      const device = devices.find(d => d.serial() === serial);
      if (!device) throw new Error('Test emulator is unavailable');
      await run(device);
    } finally {
      await Promise.all(devices.map(d => d.close()));
    }
  } finally {
    adb('uninstall', pkg);
  }
} finally {
  adb('reverse', '--remove', apiPort);
}
