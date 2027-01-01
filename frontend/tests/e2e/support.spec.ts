import { test, expect, type Page } from '@playwright/test';
import { envelope, mockAccount, seedSession, SESSION_KEY, userIdx } from './auth-fixture';

const base = 'http://127.0.0.1:5173';
test.use({ viewport: { width: 390, height: 844 } });

test('support stays reachable on public screens and never opens a guest chat', async ({ page }) => {
  const requests: string[] = [];
  page.on('request', req => { if (req.url().includes('/user/support/')) requests.push(req.url()); });
  await page.goto(base + '/#/settings/help');
  const open = page.getByRole('button', { name: 'Support', exact: true });
  await page.evaluate(() => window.scrollTo(0, document.body.scrollHeight));
  await expect(open).toBeInViewport();
  await open.click();
  const panel = page.getByRole('dialog', { name: 'Customer support' });
  await expect(panel.getByRole('textbox')).toHaveCount(0);
  await panel.getByRole('link', { name: 'Sign in' }).click();
  await expect(page).toHaveURL(/#\/login\?returnTo=%2Fsettings%2Fhelp/);
  await expect(open).toBeInViewport();
  expect(requests).toEqual([]);
});

async function enableChat(page: Page, latestReplyIdx = 0) {
  await mockAccount(page);
  await seedSession(page);
  await page.route('**/api/v1/user/current', route => route.fulfill({ json: envelope({
    idx: userIdx, nickname: 'Robin', avatarUrl: '', supportEnabled: true,
  }) }));
  await page.route('**/api/v1/user/support/status', route => route.fulfill({ json: envelope({ latestReplyIdx }) }));
}

test('chat fits a small screen, pages history and clears private content on logout', async ({ page }) => {
  await enableChat(page, 12);
  await page.route('**/api/v1/user/support/messages*', route => {
    const earlier = new URL(route.request().url()).searchParams.get('before') === '11';
    const messages = earlier ? [{ idx: 10, sender: 'agent', content: 'Earlier message', createdAt: 1798784000000 }] : [
      { idx: 11, sender: 'customer', content: 'Where can I find a payment?', createdAt: 1798784100000 },
      { idx: 12, sender: 'agent', content: 'Open your USD balance and select the payment in your activity.', createdAt: 1798784150000 },
    ];
    return route.fulfill({ json: envelope({ messages, more: !earlier, resolved: false }) });
  });
  await page.goto(base + '/#/wallet');
  await page.getByRole('button', { name: 'New reply from support' }).click();
  const panel = page.getByRole('dialog', { name: 'Customer support' });
  await panel.getByRole('button', { name: 'Load earlier messages' }).click();
  await expect(panel.getByText('Earlier message')).toBeVisible();
  await panel.getByRole('textbox').fill('Private draft');
  await page.screenshot({ path: 'test-results/support-' + test.info().project.name + '.png' });
  await page.setViewportSize({ width: 320, height: 500 });
  await expect(panel.getByRole('button', { name: 'Send message' })).toBeInViewport();
  await expect(panel.getByRole('button', { name: 'Minimize chat' })).toBeInViewport();
  await page.keyboard.press('Escape');
  await expect(panel).toHaveCount(0);
  await page.getByRole('button', { name: 'Support', exact: true }).click();
  await expect(panel.getByRole('textbox')).toHaveValue('Private draft');
  await page.evaluate(key => {
    const oldValue = localStorage.getItem(key);
    localStorage.removeItem(key);
    window.dispatchEvent(new StorageEvent('storage', { key, oldValue, newValue: null, storageArea: localStorage }));
  }, SESSION_KEY);
  await expect(panel).toHaveCount(0);
  await page.getByRole('button', { name: 'Support', exact: true }).click();
  await expect(panel.getByRole('link', { name: 'Sign in' })).toBeVisible();
  await expect(panel.getByRole('log')).toHaveCount(0);
});

test('Back dismisses unavailable support first and preserves the unsubmitted payment', async ({ page }) => {
  await enableChat(page);
  const recipient = '09876543210987654';
  await page.route('**/user/accounts', route => route.fulfill({ json: envelope({ accounts: [
    { kind: 'usd_balance', unit: 'USD', balance: '20.00', heldBalance: '0.00', totalBalance: '20.00' },
    { kind: 'reward_usd', unit: 'USD', balance: '0.00', heldBalance: '0.00', totalBalance: '0.00' },
    { kind: 'task_points', unit: 'POINT', balance: '0', heldBalance: '0', totalBalance: '0' },
  ] }) }));
  const payments: string[] = [];
  page.on('request', req => {
    if (req.method() === 'POST' && req.url().endsWith('/user/transfers')) payments.push(req.url());
  });
  await page.route('**/user/transfer-targets/resolve', route =>
    route.fulfill({ json: envelope({ idx: recipient, nickname: 'Alice', avatarUrl: '' }) }));
  await page.route('**/user/support/messages', route =>
    route.fulfill({ status: 503, json: { code: 'SERVICE_UNAVAILABLE', message: 'offline', traceId: 'support-test' } }));
  await page.goto(base + '/#/wallet');
  const button = (name: string) => page.getByRole('button', { name, exact: true });
  await page.getByRole('link', { name: 'Pay', exact: true }).click();
  await button('Manual entry').click();
  await page.getByLabel('Recipient ID').fill(recipient);
  await page.getByLabel('Transfer amount (USD)').fill('2.01');
  await button('Continue').click();
  await expect(button('Confirm payment')).toBeEnabled();
  await button('Support').click();
  const chat = page.getByRole('dialog', { name: 'Customer support' });
  await expect(chat.getByText('Could not refresh the conversation.', { exact: false })).toBeVisible();
  await chat.getByRole('textbox').fill('Please check');
  await page.goBack();
  await expect(chat).toHaveCount(0);
  await expect(page.locator('.payment-review')).toContainText(recipient);
  await expect(button('Confirm payment')).toBeEnabled();
  await button('Support').click();
  await expect(chat.getByRole('textbox')).toHaveValue('Please check');
  await button('Minimize chat').click();
  await page.goBack();
  await expect(page.locator('.payment-review')).toHaveCount(0);
  await expect(page.getByLabel('Recipient ID')).toHaveValue(recipient);
  await expect(page.getByLabel('Transfer amount (USD)')).toHaveValue('2.01');
  expect(payments).toEqual([]);
});

test('Escape and Back each dismiss only the top dialog during a reward transfer', async ({ page }) => {
  await enableChat(page);
  await page.route('**/user/reward-transfer-state', route => route.fulfill({ json: envelope({
    available: true, pro: true, minimumAmount: '2.00', rewardUsd: '3.00', pendingUsd: '0.00', fee: '0.00',
  }) }));
  await page.route('**/user/support/messages', route =>
    route.fulfill({ json: envelope({ messages: [], more: false, resolved: false }) }));
  await page.goto(base + '/#/rewards');
  const button = (name: string) => page.getByRole('button', { name, exact: true });
  await button('Withdraw').click();
  await button('Max').click();
  await button('Next').click();
  const review = page.getByRole('dialog', { name: 'Confirm withdrawal' });
  await expect(review).toBeVisible();
  for (const close of [() => page.keyboard.press('Escape'), () => page.goBack()]) {
    await button('Support').click();
    await expect(page.getByText('How can we help?')).toBeVisible();
    await close();
    await expect(page.getByRole('dialog', { name: 'Customer support' })).toHaveCount(0);
    await expect(review).toContainText('$3.00');
  }
  await page.goBack();
  await expect(review).toHaveCount(0);
  await expect(page.getByRole('textbox', { name: 'Amount (USD)' })).toHaveValue('3.00');
});
