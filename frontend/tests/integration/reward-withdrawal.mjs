// The isolated backoffice HTTP test has a Pro account with $8.00 left and mock manual review.
import { readFileSync } from 'node:fs';
import { chromium, expect } from '@playwright/test';

const { origin, product, reviewer } = JSON.parse(readFileSync(0, 'utf8'));
const browser = await chromium.launch();
try {
  const page = await browser.newPage({ viewport: { width: 390, height: 844 }, locale: 'en-US' });
  page.setDefaultTimeout(8000);
  await page.addInitScript(({ origin, product }) => {
    if (location.origin === origin && !localStorage.getItem('dexwallet:user:session')) {
      localStorage.setItem('dexwallet:user:session', JSON.stringify({ generation: crypto.randomUUID(), token: product }));
    }
  }, { origin, product });
  const link = name => page.getByRole('link', { name, exact: true });
  const button = name => page.getByRole('button', { name, exact: true });
  const rewards = page.getByRole('region', { name: 'Withdrawable rewards' });
  let submissions = 0;
  page.on('request', req => {
    if (req.method() === 'POST' && req.url().endsWith('/v1/user/reward-transfers')) submissions++;
  });

  await page.goto(`${origin}/#/rewards`);
  await expect(rewards).toContainText('8.00 USD');
  await button('Withdraw').click();
  await button('Max').click();
  await button('Next').click();
  const dialog = page.getByRole('dialog');
  await expect(dialog).toContainText('$8.00');
  await expect(dialog).toContainText('$0.00');
  await dialog.getByRole('button', { name: 'Edit amount' }).click();
  await expect(page.getByRole('textbox', { name: 'Amount (USD)' })).toHaveValue('8.00');
  await button('Next').click();
  expect(submissions).toBe(0);
  const submitted = page.waitForResponse(res => res.request().method() === 'POST' && res.url().endsWith('/v1/user/reward-transfers'));
  await dialog.getByRole('button', { name: 'Confirm transfer' }).click();
  const { data } = await (await submitted).json();
  expect(data).toMatchObject({ status: 'pending_review', amount: '8.00', fee: '0.00' });
  await expect(page.getByRole('heading', { name: 'Awaiting manual review' })).toBeVisible();
  const detail = `${origin}/#/reward-transfers/${data.idx}`;
  await expect(page).toHaveURL(detail);

  await link('Go to home').click();
  await expect(page).toHaveURL(`${origin}/#/wallet`);
  await page.reload();
  await link('Tasks').click();
  await link('Rewards').click();
  await expect(rewards).toContainText('0.00 USD');
  await button('Withdraw').click();
  await expect(page.getByRole('dialog')).toContainText('You need $2.00 more.');
  await button('Got it').click();
  await link('My reward transfers').click();
  const row = page.getByRole('link').filter({ hasText: data.idx });
  await expect(row).toContainText('Awaiting manual review');
  await row.click();
  await expect(page).toHaveURL(detail);
  await expect(page.getByText('$8.00', { exact: true })).toBeVisible();

  const history = `${origin}/#/records?view=orders&status=processing&businessIdx=${data.idx}`;
  await page.goto(history);
  await expect(link(data.idx)).toHaveCount(1);
  await expect(page.getByRole('article')).toContainText('In progress');
  await link(data.idx).click();
  await expect(page).toHaveURL(detail);

  // Only the test runner has the reviewer session. The browser stays signed in as the product user.
  const response = await fetch(`${origin}/api/v1/admin/reward-transfers/${data.idx}/review`, {
    method: 'POST', headers: { Authorization: `Bearer ${reviewer}`, 'Content-Type': 'application/json' },
    body: JSON.stringify({ decision: 'reject', reason: 'Browser review returned rewards' }),
  });
  expect(response.status).toBe(200);
  await button('Refresh records').click();
  await expect(page.getByRole('heading', { name: 'Rejected · Rewards returned' })).toBeVisible();
  await expect(page.getByText('Browser review returned rewards')).toBeVisible();
  await link('Back').click();
  await expect(page).toHaveURL(history);
  await button('Refresh records').click();
  await expect(page.getByText('No matching orders in this history.')).toBeVisible();
  await button('Unsuccessful').click();
  await expect(link(data.idx)).toHaveCount(1);
  await expect(page.getByRole('article')).toContainText('Rejected · Rewards returned');
  await link(data.idx).click();
  await link('Reward records').click();
  await expect(page).toHaveURL(`${origin}/#/records?kind=reward_usd`);
  const entries = link(data.idx);
  await expect(entries).toHaveCount(2);
  await button('Filter').click();
  await page.getByText('More filters', { exact: true }).click();
  await page.getByLabel('Business ID', { exact: true }).fill(data.idx);
  await page.getByLabel('Ledger activity').selectOption('posted');
  await button('Apply').click();
  await expect(page).toHaveURL(new RegExp('businessIdx=' + data.idx));
  await expect(entries).toHaveCount(2);
  await button('Income').click();
  await expect(entries).toHaveCount(1);
  await expect(page.getByRole('article')).toContainText('Rejected · Rewards returned');
  await entries.first().click();
  await expect(page).toHaveURL(detail);
  await link('Back').click();
  await expect(entries).toHaveCount(1);
  await button('Expenses').click();
  await expect(page.getByRole('article')).toContainText('−8.00 USD');
  await entries.first().click();
  await link('Return to rewards to apply again').click();
  await expect(rewards).toContainText('8.00 USD');
  expect(submissions).toBe(1);
  console.log('One application, $8.00 → $0.00 pending → $8.00 returned. Reopened by history and both ledger entries.');
} finally {
  await browser.close();
}
