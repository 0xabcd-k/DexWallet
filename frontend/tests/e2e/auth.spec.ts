import { test, expect } from '@playwright/test';
import { browserToken, envelope, mockAccount, seedSession, SESSION_KEY, telegramLaunch, userIdx } from './auth-fixture';
const base = 'http://127.0.0.1:5173';
test.use({ viewport: { width: 390, height: 844 } });

test('email login, errors, source recovery, profile, reload and logout', async ({ page }) => {
  await mockAccount(page);
  await page.goto(`${base}/#/account`);
  await expect(page).toHaveURL(/\/login\?returnTo=%2Faccount/);
  await page.getByLabel('Email', { exact: true }).fill('Alice@example.com');
  await page.getByRole('combobox').selectOption('zh-CN');
  await expect(page.getByLabel('邮箱', { exact: true })).toHaveValue('Alice@example.com');
  await page.getByRole('combobox').selectOption('en');
  await page.getByRole('button', { name: 'Send code', exact: true }).click();
  await expect(page.getByRole('button', { name: /Resend in/ })).toBeDisabled();
  await page.getByLabel('Verification code', { exact: true }).fill('000000');
  await page.getByRole('button', { name: 'Sign in', exact: true }).click();
  await expect(page.getByRole('alert')).toContainText('invalid or expired');
  await page.getByLabel('Verification code', { exact: true }).fill('123456');
  await page.getByRole('button', { name: 'Sign in', exact: true }).click();
  await expect(page).toHaveURL(`${base}/#/settings`);
  await expect(page.getByText(userIdx, { exact: true })).toBeVisible();
  await page.getByRole('button', { name: 'Edit nickname' }).click();
  await page.getByLabel('Nickname', { exact: true }).fill('My product name');
  await page.getByRole('button', { name: 'Save nickname' }).click();
  await expect(page.getByRole('status')).toContainText('has been saved');
  await page.reload(); await expect(page.getByText('My product name')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Replace', exact: true })).toBeDisabled();
  await expect(page.getByRole('button', { name: 'Unlink', exact: true })).toBeDisabled();
  await page.screenshot({ path: `test-results/identities-${test.info().project.name}.png`, fullPage: true });
  await expect(page.getByRole('button', { name: 'Switch account', exact: true })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Sign out everywhere', exact: true })).toHaveCount(0);
  await page.getByRole('button', { name: 'Sign out', exact: true }).click();
  await expect(page).toHaveURL(`${base}/#/wallet`);
  expect(await page.evaluate(key => JSON.parse(localStorage.getItem(key)!).token, SESSION_KEY)).toBeNull();
});

test('leaving sign-in keeps the original identity request and business destination', async ({ page }) => {
  const source = `${base}/#/settings?required=telegram&returnTo=%2Ftasks`;
  await page.goto(source);
  await page.getByRole('link', { name: 'Sign in', exact: true }).click();
  await expect(page.getByRole('heading', { name: 'Sign in', exact: true })).toBeVisible();
  await page.getByRole('link', { name: 'Back', exact: true }).click();
  await expect(page).toHaveURL(source);
});

test('signing in from settings keeps the original statement filter on return', async ({ page }) => {
  await mockAccount(page);
  const source = `${base}/#/records?kind=reward_usd`;
  await page.goto(source);
  await page.getByRole('link', { name: 'Settings', exact: true }).click();
  await page.getByRole('link', { name: 'Sign in', exact: true }).click();
  await page.getByLabel('Email', { exact: true }).fill('Alice@example.com');
  await page.getByRole('button', { name: 'Send code', exact: true }).click();
  await page.getByLabel('Verification code', { exact: true }).fill('123456');
  await page.getByRole('button', { name: 'Sign in', exact: true }).click();
  await expect(page.getByText(userIdx, { exact: true })).toBeVisible();
  await page.getByRole('link', { name: 'Back', exact: true }).click();
  await expect(page).toHaveURL(source);
});

test('narrow email login expires locally and resends without submitting the previous code', async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 640 });
  await page.clock.install();
  await mockAccount(page);
  let sends = 0;
  let logins = 0;
  page.on('request', request => { if (request.url().endsWith('/auth/email/login')) logins++; });
  await page.route('**/api/v1/user/auth/email/code', async route => {
    const expiresAt = await page.evaluate(() => Math.floor(Date.now() / 1000) + 300);
    await route.fulfill({ json: envelope({ challenge: String(++sends).repeat(64), expiresAt }) });
  });
  await page.goto(`${base}/#/login`);
  const address = 'very.long.email.address.for.narrow.screens@example.com';
  const email = page.getByLabel('Email', { exact: true });
  await email.fill(address);
  await page.screenshot({ path: `test-results/login-${test.info().project.name}.png` });
  await page.getByRole('button', { name: 'Send code', exact: true }).click();
  const code = page.getByLabel('Verification code', { exact: true });
  await code.fill('123 45');
  const login = page.getByRole('button', { name: 'Sign in', exact: true });
  await expect(login).toBeDisabled();
  await code.fill('123 456');
  await expect(login).toBeEnabled();
  await expect(code).toHaveValue('123456');
  await code.click({ position: { x: 8, y: 22 } });
  await page.keyboard.press('9');
  await expect(code).toHaveValue('923456');
  await page.clock.fastForward(61_000);
  const resend = page.getByRole('button', { name: 'Send a new code' });
  await expect(resend).toBeEnabled();
  await page.clock.fastForward(240_000);
  await expect(page.getByRole('alert')).toContainText('expired');
  await expect(login).toBeDisabled();
  await expect(code).toBeDisabled();
  expect(await page.locator('main').evaluate(el => el.scrollWidth <= el.clientWidth)).toBe(true);
  await page.screenshot({ path: `test-results/expired-${test.info().project.name}.png` });
  await resend.click();
  await expect(code).toBeEnabled();
  await expect(code).toHaveValue('');
  await expect(login).toBeDisabled();
  await page.getByRole('button', { name: 'Use a different email' }).click();
  await expect(email).toHaveValue(address);
  expect(sends).toBe(2);
  expect(logins).toBe(0);
});

test('Mini App keeps the shared settings entries and never performs App-only actions', async ({ page }) => {
  const state = await mockAccount(page);
  await page.goto(`${base}/#${telegramLaunch()}`);
  await expect(page).toHaveURL(`${base}/#/wallet`);
  await page.getByRole('link', { name: 'Settings', exact: true }).click();
  await expect(page.getByText('Telegram Test', { exact: false })).toBeVisible();
  expect(state.tokenRequests).toHaveLength(1);
  state.email = 'Alice@example.com';
  await page.reload();
  await expect(page.getByText(state.email, { exact: true })).toBeVisible();
  const telegram = page.locator('.settings-identity').filter({ has: page.getByRole('heading', { name: 'Telegram', exact: true }) });
  await expect(telegram.getByText('Telegram ID · 7')).toBeVisible();
  const writes: string[] = [];
  page.on('request', r => { if (r.method() !== 'GET' && r.url().includes('/v1/user/')) writes.push(r.url()); });
  const before = await page.evaluate(key => localStorage.getItem(key), SESSION_KEY);
  const guide = page.getByRole('dialog');
  for (const action of [
    telegram.getByRole('button', { name: 'Replace', exact: true }), telegram.getByRole('button', { name: 'Unlink' }),
    ...['Switch account', 'Sign out', 'Wallet management'].map(name => page.getByRole('button', { name })),
  ]) {
    await action.click();
    await expect(guide).toContainText('Continue in the App');
    await expect(guide).toContainText('The official App download is not available yet.');
    await guide.getByRole('button', { name: 'Got it' }).click();
    await expect(guide).toHaveCount(0);
    await expect(page).toHaveURL(`${base}/#/settings`);
  }
  await expect(page.getByRole('heading', { name: 'Account actions', exact: true })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Sign out everywhere' })).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Replace', exact: true }).first()).toBeEnabled();
  expect(writes).toEqual([]);
  expect(await page.evaluate(key => localStorage.getItem(key), SESSION_KEY)).toBe(before);
  await page.getByRole('combobox').selectOption('zh-CN');
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  await page.screenshot({ path: `test-results/settings-zh-${test.info().project.name}.png`, fullPage: true });
  await page.getByRole('button', { name: '退出登录' }).click();
  await expect(guide).toContainText('小程序会保留当前账户');
  await guide.getByRole('button', { name: '知道了' }).click();
  await page.getByRole('combobox').selectOption('en');
  expect(state.tokenRequests).toHaveLength(1);
  state.unavailable = true;
  await page.reload();
  await expect(page.getByRole('alert')).toContainText('temporarily unavailable');
  await expect(page.getByRole('button', { name: 'Try again', exact: true })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Sign out', exact: true })).toHaveCount(0);
});

test('binding conflict keeps account; success returns to source and new version survives replacement', async ({ page }) => {
  const state = await mockAccount(page); await seedSession(page);
  await page.goto(`${base}/#${telegramLaunch()}`);
  await page.goto(`${base}/#/identities?required=telegram&returnTo=%2Frewards`);
  await expect(page.getByRole('status').filter({ hasText: 'Link Telegram' })).toBeVisible();
  await page.getByRole('button', { name: 'Link', exact: true }).click();
  state.occupied = true;
  await expect(page.getByText('Telegram ID · 7')).toBeVisible();
  await page.getByRole('button', { name: 'Use this Telegram identity' }).click();
  await expect(page.getByRole('alert')).toContainText('another account');
  expect(await page.evaluate(key => JSON.parse(localStorage.getItem(key)!).token !== null, SESSION_KEY)).toBe(true);
  state.occupied = false;
  await page.getByRole('button', { name: 'Use this Telegram identity' }).click();
  await expect(page).toHaveURL(`${base}/#/rewards`);
  await page.goto(`${base}/#/identities`);
  await page.getByRole('button', { name: 'Replace', exact: true }).first().click();
  await page.getByLabel('Email', { exact: true }).fill('New@example.com');
  await page.getByRole('button', { name: 'Send code', exact: true }).click();
  await page.getByLabel('Verification code', { exact: true }).fill('123456');
  await page.getByRole('button', { name: 'Verify and link' }).click();
  await expect(page.getByRole('dialog')).toContainText('24 hours');
  const confirm = page.getByRole('button', { name: 'Confirm', exact: true });
  await confirm.click({ trial: true });
  await page.screenshot({ path: `test-results/replace-${test.info().project.name}.png`, animations: 'disabled' });
  state.restrictedUntil = new Date(Date.now() + 7_200_000).toISOString();
  await confirm.click();
  await expect(page).toHaveURL(`${base}/#/settings`);
  await expect(page.getByText('New@example.com', { exact: true })).toBeVisible();
  await expect(page.locator('.settings-warning time')).toHaveAttribute('datetime', state.restrictedUntil);
  await page.reload(); await expect(page.getByText(userIdx, { exact: true })).toBeVisible();
});

test('503 retains credentials, 401 requests login and never follows external return targets', async ({ page }) => {
  const state = await mockAccount(page); await seedSession(page);
  state.unavailable = true;
  await page.goto(`${base}/#/account`);
  await expect(page.getByRole('alert')).toContainText('temporarily unavailable');
  expect(await page.evaluate(key => JSON.parse(localStorage.getItem(key)!).token !== null, SESSION_KEY)).toBe(true);
  state.unavailable = false;
  await page.getByRole('button', { name: 'Try again', exact: true }).click();
  await expect(page.getByText(userIdx, { exact: true })).toBeVisible();
  state.version++;
  await page.reload(); await expect(page.getByRole('link', { name: 'Sign in', exact: true })).toBeVisible();
  await page.goto(`${base}/#/login?returnTo=https%3A%2F%2Fevil.example`);
  await page.getByLabel('Email', { exact: true }).fill('Alice@example.com');
  await page.getByRole('button', { name: 'Send code', exact: true }).click();
  await page.getByLabel('Verification code', { exact: true }).fill('123456');
  await page.getByRole('button', { name: 'Sign in', exact: true }).click();
  await expect(page).toHaveURL(`${base}/#/settings`);
});

test('late renewal cannot restore logout, and another tab observes logout', async ({ page, context }) => {
  await mockAccount(page); await seedSession(page); await page.goto(`${base}/#/account`);
  await expect(page.getByText(userIdx, { exact: true })).toBeVisible();
  const other = await context.newPage(); await mockAccount(other); await other.goto(`${base}/#/account`);
  await expect(other.getByText(userIdx, { exact: true })).toBeVisible();
  let release: () => void = () => {}; const held = new Promise<void>(resolve => { release = resolve; });
  await page.route('**/api/v1/user/current', async route => { await held; await route.fulfill({ headers: { 'X-Access-Token': browserToken(1, Math.floor(Date.now() / 1000) + 259300) }, json: envelope({ idx: userIdx, nickname: 'Changed', avatarUrl: '' }) }).catch(() => {}); });
  await page.getByRole('button', { name: 'Edit nickname' }).click();
  await page.getByLabel('Nickname').fill('Changed'); await page.getByRole('button', { name: 'Save nickname' }).click();
  await expect(page.getByRole('status')).toContainText('has been saved');
  await page.getByRole('button', { name: 'Sign out', exact: true }).click(); release();
  await expect(page).toHaveURL(`${base}/#/wallet`); await expect(other.getByRole('link', { name: 'Sign in', exact: true })).toBeVisible();
  expect(await page.evaluate(key => JSON.parse(localStorage.getItem(key)!).token, SESSION_KEY)).toBeNull();
});

test('lost replacement response requires fresh login and never replays the mutation', async ({ page }) => {
  const state = await mockAccount(page); state.telegram = true; const originalToken = browserToken(); await seedSession(page, originalToken);
  let calls = 0;
  await page.route('**/api/v1/user/identities/email/verify', async route => {
    calls++; const input: Record<string, string> = route.request().postDataJSON();
    expect(input).not.toHaveProperty('requestToken');
    expect(route.request().headers().authorization).toBe(`Bearer ${originalToken}`);
    state.version++; state.email = input.email!; return route.abort();
  });
  await page.goto(`${base}/#/identities`);
  await page.getByRole('button', { name: 'Replace', exact: true }).first().click();
  await page.getByLabel('Email', { exact: true }).fill('Recovered@example.com');
  await page.getByRole('button', { name: 'Send code', exact: true }).click();
  await page.getByLabel('Verification code', { exact: true }).fill('123456');
  await page.getByRole('button', { name: 'Verify and link' }).click();
  await page.getByRole('button', { name: 'Confirm', exact: true }).click();
  await expect(page.getByRole('link', { name: 'Sign in', exact: true })).toBeVisible();
  await expect(page.getByRole('alert')).toContainText('could not confirm the identity change');
  expect(calls).toBe(1);
  expect(await page.evaluate(key => JSON.parse(localStorage.getItem(key)!).token, SESSION_KEY)).toBeNull();
  await page.getByRole('link', { name: 'Sign in', exact: true }).click();
  await page.getByLabel('Email', { exact: true }).fill(state.email);
  await page.getByRole('button', { name: 'Send code', exact: true }).click();
  await page.getByLabel('Verification code', { exact: true }).fill('123456');
  await page.getByRole('button', { name: 'Sign in', exact: true }).click();
  await expect(page.getByText('Recovered@example.com')).toBeVisible();
  expect(calls).toBe(1);
});

test('blocked browser storage still allows memory-only email login', async ({ page }) => {
  await page.addInitScript(() => {
    Object.defineProperty(window, 'localStorage', { get() { throw new DOMException('blocked', 'SecurityError'); } });
    Object.defineProperty(navigator, 'locks', { value: { request() { return Promise.reject(new DOMException('blocked', 'SecurityError')); } } });
  });
  await mockAccount(page); await page.goto(`${base}/#/account`);
  await expect(page.getByText('Sign-in is kept only on this page', { exact: false })).toBeVisible();
  await page.getByLabel('Email', { exact: true }).fill('Alice@example.com');
  await page.getByRole('button', { name: 'Send code', exact: true }).click();
  await page.getByLabel('Verification code', { exact: true }).fill('123456');
  await page.getByRole('button', { name: 'Sign in', exact: true }).click();
  await expect(page.getByText(userIdx, { exact: true })).toBeVisible();
  await page.reload(); await expect(page.getByRole('link', { name: 'Sign in', exact: true })).toBeVisible();
});

test('Mini App stops a stepwise Telegram replacement after the server preview', async ({ page }) => {
  const state = await mockAccount(page);
  await seedSession(page);
  let previews = 0;
  await page.route('**/api/v1/user/identities/impact', route => {
    previews++;
    return route.fulfill({ json: envelope({ revision: 2, replacement: true, restrictionSeconds: 86400, restrictedUntil: '' }) });
  });
  await page.goto(`${base}/#${telegramLaunch()}`);
  await page.getByRole('link', { name: 'Settings' }).click();
  await page.getByRole('button', { name: 'Link', exact: true }).click();
  await page.getByRole('button', { name: 'Use this Telegram identity' }).click();
  await expect(page.getByRole('dialog')).toContainText('Changing or unlinking Telegram requires the App');
  await page.getByRole('button', { name: 'Got it' }).click();
  await expect(page.getByRole('button', { name: 'Cancel', exact: true })).toBeEnabled();
  expect(previews).toBe(1);
  expect(state.tokenRequests).toEqual([]);
  expect(state.telegram).toBe(false);
});

test('unknown Mini App identity result pauses silent sign-in across refresh and never replays unlink', async ({ page }) => {
  const state = await mockAccount(page);
  state.telegram = true;
  await seedSession(page);
  let calls = 0;
  await page.route('**/api/v1/user/identities/unbind', route => {
    calls++;
    expect(route.request().postDataJSON()).toEqual({ identity: 'email' });
    return route.abort();
  });
  await page.goto(`${base}/#${telegramLaunch()}`);
  await page.getByRole('link', { name: 'Settings' }).click();
  await page.getByRole('button', { name: 'Unlink', exact: true }).first().click();
  await page.getByRole('button', { name: 'Confirm', exact: true }).click();
  await expect(page.getByRole('alert')).toContainText('could not confirm the identity change');
  await page.getByRole('button', { name: 'Continue in the App' }).click();
  await expect(page.getByRole('dialog')).toContainText('check the original account');
  await page.getByRole('button', { name: 'Got it' }).click();
  await page.reload();
  await expect(page.getByRole('alert')).toContainText('could not confirm the identity change');
  await expect(page.getByLabel('Email', { exact: true })).toHaveCount(0);
  await page.getByRole('button', { name: 'Sign in with Telegram' }).click();
  await expect(page.getByRole('dialog')).toContainText('still linked to the original account');
  await page.getByRole('button', { name: 'Cancel', exact: true }).click();
  await expect(page.getByRole('dialog')).toHaveCount(0);
  expect(calls).toBe(1);
  expect(state.tokenRequests).toEqual([]);
});

test('restriction read failure can be retried and unlinking does not shorten an existing restriction', async ({ page }) => {
  const state = await mockAccount(page);
  state.telegram = true;
  state.restrictedUntil = new Date(Date.now() + 3600000).toISOString();
  await seedSession(page);
  let unavailable = true;
  await page.route('**/api/v1/user/transfer-policy', route => unavailable ?
    route.fulfill({ status: 503, json: { code: 'SERVICE_UNAVAILABLE', message: 'offline', traceId: 'offline' } }) : route.fallback());
  await page.goto(`${base}/#/settings`);
  await expect(page.getByText('Unable to check the payment restriction.')).toBeVisible();
  unavailable = false;
  await page.getByRole('button', { name: 'Try again' }).click();
  const until = page.locator('.settings-warning time');
  await expect(until).toHaveAttribute('datetime', state.restrictedUntil);
  await page.getByRole('button', { name: 'Unlink', exact: true }).first().click();
  await page.getByRole('dialog').getByRole('button', { name: 'Confirm' }).click();
  await expect(page.getByText('Not linked', { exact: true })).toBeVisible();
  await expect(until).toHaveAttribute('datetime', state.restrictedUntil);
  await expect(page.getByRole('button', { name: 'Unlink' })).toBeDisabled();
});

test('a pending identity preview keeps the old binding and cannot submit after leaving settings', async ({ page }) => {
  const state = await mockAccount(page);
  state.telegram = true;
  await seedSession(page);
  let release!: () => void;
  const held = new Promise<void>(resolve => { release = resolve; });
  await page.route('**/api/v1/user/identities/impact', async route => {
    await held;
    await route.fulfill({ json: envelope({ revision: 1, replacement: false, restrictionSeconds: 0, restrictedUntil: '' }) });
  });
  await page.goto(`${base}/#/settings`);
  await page.getByRole('button', { name: 'Replace', exact: true }).first().click();
  await page.getByLabel('Email', { exact: true }).fill('change@example.test');
  await page.getByRole('button', { name: 'Send code' }).click();
  await page.getByLabel('Verification code').fill('123456');
  const preview = page.waitForRequest(r => r.url().endsWith('/identities/impact'));
  await page.getByRole('button', { name: 'Verify and link' }).click();
  await preview;
  await expect(page.getByText(state.email, { exact: true })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Cancel', exact: true })).toBeDisabled();
  await expect(page.getByRole('button', { name: 'Unlink' }).first()).toBeDisabled();
  await page.getByRole('link', { name: 'Back', exact: true }).click();
  await expect(page).toHaveURL(`${base}/#/wallet`);
  const done = page.waitForResponse(r => r.url().endsWith('/identities/impact'));
  release();
  await done;
  await page.getByRole('link', { name: 'Settings' }).click();
  await expect(page.getByText('Alice@example.com', { exact: true })).toBeVisible();
  expect(state.tokenRequests).toEqual([]);
});
