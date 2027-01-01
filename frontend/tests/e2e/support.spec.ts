import { test, expect } from '@playwright/test';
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

test('chat fits a small screen, pages history and clears private content on logout', async ({ page }) => {
  await mockAccount(page);
  await seedSession(page);
  await page.route('**/api/v1/user/current', route => route.fulfill({ json: envelope({
    idx: userIdx, nickname: 'Robin', avatarUrl: '', supportEnabled: true,
  }) }));
  await page.route('**/api/v1/user/support/status', route => route.fulfill({ json: envelope({ latestReplyIdx: 12 }) }));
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
