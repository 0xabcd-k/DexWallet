// Launched by the isolated Go HTTP integration test. No API response fixtures.
import { readFileSync } from 'node:fs';
import { chromium, expect } from '@playwright/test';

const { origin, inviter, friend } = JSON.parse(readFileSync(0, 'utf8'));
const browser = await chromium.launch();

async function account(token) {
  const page = await browser.newPage({ viewport: { width: 390, height: 844 }, locale: 'en-US' });
  page.setDefaultTimeout(8000);
  await page.addInitScript(({ origin, token }) => {
    if (location.origin === origin && !localStorage.getItem('dexwallet:user:session')) {
      localStorage.setItem('dexwallet:user:session', JSON.stringify({ generation: crypto.randomUUID(), token }));
    }
  }, { origin, token });
  page.on('pageerror', e => console.error(e.message));
  page.on('response', response => {
    if (!response.ok()) console.error(response.status(), new URL(response.url()).pathname);
  });
  return page;
}

const button = (page, name) => page.getByRole('button', { name, exact: true });
const row = (page, title) => page.getByRole('article').filter({ has: page.getByRole('link', { name: title, exact: true }) });

async function openTask(page, title) {
  await page.goto(`${origin}/#/tasks`);
  await row(page, title).getByRole('link', { name: 'Start task' }).click();
}

async function complete(page, title, action) {
  await button(page, 'Go').click();
  await page.getByRole('dialog', { name: title }).getByRole('button', { name: 'Open Telegram to start' }).click();
  await button(page, 'Check membership').click();
  if (action !== 'Check and claim rewards') {
    await expect(button(page, action)).toBeDisabled();
    await page.getByRole('checkbox').check();
  }
  await button(page, action).click();
  await expect(page.getByRole('heading', { name: 'Task completed and rewards settled' })).toBeVisible();
}

async function invite(alice, bob, title) {
  await alice.goto(`${origin}/#/tasks`);
  await button(row(alice, title), 'Invite').click();
  const input = alice.getByRole('dialog').getByRole('textbox');
  await expect(input).toBeVisible();
  const link = new URL(await input.inputValue());
  expect(link.origin).toBe(origin);
  expect(link.hash).toMatch(/^#\/tasks\/0\d+\?invitationIdx=0\d+$/);
  await bob.goto(link.href);
  await expect(bob.getByText('Helping Alice')).toBeVisible();
}

async function drawWithEarnedPoints(page) {
  const requests = [];
  page.on('request', req => {
    if (req.method() === 'POST' && req.url().endsWith('/v1/user/draws')) requests.push(req);
  });
  const balances = () => page.waitForResponse(res => res.url().endsWith('/v1/user/draw-state')).then(async res => (await res.json()).data);
  const initial = balances();
  await page.goto(`${origin}/#/rewards`);
  await page.getByRole('link', { name: 'Points draw' }).click();
  const before = await initial;
  expect(before.points).toBe('300');
  await button(page, 'Draw once for 100 points').click();
  expect(requests).toHaveLength(0);
  const settled = page.waitForResponse(res => res.request().method() === 'POST' && res.url().endsWith('/v1/user/draws'));
  const refreshed = balances();
  await button(page, 'Confirm draw').click();
  const result = (await (await settled).json()).data;
  const after = await refreshed;
  const cents = usd => BigInt(usd.replace('.', ''));
  expect(after.points).toBe('200');
  expect(cents(after.rewardUsd) - cents(before.rewardUsd)).toBe(cents(result.rewardUsd));
  const fruits = ['', 'Cherries', 'Lemon', 'Grapes', 'Watermelon', 'Orange', 'Apple', 'Star'];
  const name = result.symbols.map(n => fruits[n]).join(' · ');
  const machine = page.getByRole('region', { name: 'Fruit reels' });
  await expect(machine.getByRole('img', { name })).toBeVisible();
  await expect(machine).toContainText(`+$${result.rewardUsd}`);
  await page.getByRole('link', { name: /All draws/ }).click();
  await page.getByRole('link').filter({ has: page.getByRole('img', { name }) }).click();
  await expect(page).toHaveURL(`${origin}/#/draws/${result.idx}`);
  await page.reload();
  await expect(page.getByRole('img', { name })).toBeVisible();
  await expect(page.getByText(`+$${result.rewardUsd}`)).toBeVisible();
  await expect(page.getByRole('definition').first()).toHaveText('100');
  await expect(page.getByText(result.versionName, { exact: true })).toBeVisible();
  expect(requests).toHaveLength(1);
  console.log(`One draw from earned points: 300 → 200, +$${result.rewardUsd}, ${name}. History matches.`);
}

try {
  const alice = await account(inviter);
  const bob = await account(friend);
  await openTask(alice, 'Welcome');
  await complete(alice, 'Welcome', 'Check and claim rewards');
  await invite(alice, bob, 'Welcome');
  await complete(bob, 'Welcome', 'Confirm help and claim');
  await expect(bob.getByRole('heading', { name: 'First task reward' })).toBeVisible();
  await button(alice.getByRole('dialog'), 'Close').click();
  await invite(alice, bob, 'Boost');
  await complete(bob, 'Boost', 'Confirm help');
  await expect(bob.getByText(/No reward was credited/)).toBeVisible();
  await openTask(bob, 'Bonus');
  await complete(bob, 'Bonus', 'Check and claim rewards');

  await alice.getByRole('dialog').getByRole('link', { name: 'Invitation results' }).click();
  const totals = alice.getByRole('region', { name: 'Lifetime totals' }).getByRole('definition');
  const expected = ['1', '2', '250', '50'];
  await expect(totals).toHaveText(expected);
  for (const [title, points] of [['Welcome', 100], ['Boost', 150], ['Bonus', 50]]) {
    const entry = alice.getByRole('article').filter({ hasText: title });
    await expect(entry).toContainText('Bob');
    await expect(entry).toContainText(`+${points}`);
  }
  const bonus = alice.getByRole('article').filter({ hasText: 'Bonus' });
  const creditedAt = await bonus.locator('time').getAttribute('datetime');
  const day = new Date(creditedAt).toISOString().slice(0, 10);
  await alice.getByRole('link', { name: 'Direct friends' }).click();
  await expect(alice.getByRole('heading', { name: 'My friends' })).toBeVisible();
  await alice.getByRole('link', { name: /Bob/ }).click();
  await alice.getByRole('button', { name: /Edit filters/ }).click();
  await button(alice, 'Referral commission').click();
  for (const name of [/Choose start date/, /Choose end date/]) {
    await alice.getByRole('button', { name }).click();
    await button(alice, day).click();
  }
  await button(alice, 'Show results').click();
  await expect(alice.getByRole('article')).toHaveCount(1);
  await expect(totals).toHaveText(expected);
  const filtered = alice.url();
  await bonus.getByRole('link').click();
  await expect(alice.getByRole('heading', { name: 'Earning details' })).toBeVisible();
  await expect(alice.getByRole('definition').filter({ hasText: 'Bonus' })).toBeVisible();
  await expect(alice.getByRole('definition').filter({ hasText: 'Bob' })).toBeVisible();
  await expect(alice.getByText(/\+50/)).toBeVisible();
  const earning = alice.url();
  await alice.getByRole('link', { name: 'Records', exact: true }).click();
  await expect(alice).toHaveURL(`${origin}/#/records?kind=task_points`);
  await expect(alice.getByRole('article').filter({ hasText: 'Bonus' })).toContainText('+50');
  await alice.getByRole('link', { name: 'Back', exact: true }).click();
  await expect(alice).toHaveURL(earning);
  await expect(alice.getByRole('heading', { name: 'Earning details' })).toBeVisible();
  await expect(alice.getByRole('definition').filter({ hasText: 'Bob' })).toBeVisible();
  console.log('Points statement restored the original invitation earning.');
  await alice.getByRole('link', { name: 'Back', exact: true }).click();
  await expect(alice).toHaveURL(filtered);
  await expect(alice.getByRole('article')).toHaveCount(1);
  await button(alice, 'Clear filters').click();
  await expect(alice.getByRole('article')).toHaveCount(3);
  await bob.goto(`${origin}/#/invitations`);
  await expect(bob.getByRole('region', { name: 'Lifetime totals' }).getByRole('definition')).toHaveText(['0', '0', '0', '0']);
  await expect(bob.getByText('No invitation earnings yet.')).toBeVisible();
  console.log('Two product accounts: 1 direct friend, 2 assists, 250 assistance points, 50 commission points.');
  await drawWithEarnedPoints(alice);
} finally { await browser.close(); }
