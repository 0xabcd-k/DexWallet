// Opt-in TestProductSessionHTTP fixture. Only this Node driver has agent credentials.
import { readFileSync } from 'node:fs';
import { chromium, expect, request } from '@playwright/test';

const { origin, launch, otherToken, echo, agent } = JSON.parse(readFileSync(0, 'utf8'));
const browser = await chromium.launch();
const desk = await request.newContext({ baseURL: echo, extraHTTPHeaders: { Authorization: 'Bearer ' + agent } });
const api = origin + '/api/v1/user/support';
const page = await browser.newPage({ viewport: { width: 390, height: 844 }, locale: 'en-US' });
page.setDefaultTimeout(8000);
const button = name => page.getByRole('button', { name, exact: true });
const link = name => page.getByRole('link', { name, exact: true });
const input = page.getByRole('textbox', { name: 'Message support' });
const text = '请帮我核对一笔付款 👋';
try {
  const launchParams = new URLSearchParams({
    tgWebAppData: launch, tgWebAppVersion: '8.0', tgWebAppPlatform: 'web', tgWebAppThemeParams: '{}',
  });
  const login = page.waitForResponse(origin + '/api/v1/user/auth/telegram/login');
  await page.goto(origin + '/#' + launchParams);
  const { data: { userIdx, accessToken } } = await (await login).json();
  await expect(link('USD balance')).toBeVisible();
  await button('Support').click();
  await expect(page.getByText('How can we help?')).toBeVisible();
  await input.fill(text);
  await button('Minimize chat').click();
  await link('Tasks').click();
  await button('Support').click();
  await expect(input).toHaveValue(text);

  // Lose the actual Echo receipt. Retry through the UI with the same id.
  const writes = [];
  await page.route(api + '/messages', async route => {
    if (route.request().method() !== 'POST') return route.continue();
    writes.push(route.request().postDataJSON());
    const stored = await route.fetch();
    expect(stored.status()).toBe(200);
    if (writes.length === 1) return route.abort('connectionreset');
    await route.fulfill({ response: stored });
  });
  await button('Send message').click();
  await button('Try again').click();
  await expect(page.getByRole('log').getByText(text)).toHaveCount(1);
  await expect(input).toHaveValue('');
  expect(writes).toHaveLength(2);
  expect(writes[0]).toEqual(writes[1]);
  expect(Object.keys(writes[0]).sort()).toEqual(['content', 'messageIdx']);

  const inbox = await (await desk.get('/api/agent/inbox')).json();
  expect(inbox.conversations).toHaveLength(1);
  const conversation = inbox.conversations[0];
  expect(conversation).toMatchObject({ user_idx: userIdx, preview: text, unread: 1 });
  const messages = '/api/agent/conversations/' + conversation.idx + '/messages';
  const answer = '收到，正在核对。';
  const reply = await desk.post(messages, { data: { message_idx: 'answer-1', content: answer } });
  expect(reply.ok()).toBe(true);
  const { idx } = await reply.json();
  const headers = { Authorization: 'Bearer ' + accessToken };
  await expect.poll(async () => {
    const status = await page.request.get(api + '/status', { headers });
    return (await status.json()).data.latestReplyIdx;
  }).toBe(idx);
  await expect(page.getByRole('log').getByText(answer)).toBeVisible({ timeout: 9000 });
  await button('Minimize chat').click();
  await desk.post(messages, { data: { message_idx: 'answer-2', content: '可以在账单中查看。' } });
  await expect(button('New reply from support')).toBeVisible({ timeout: 25000 });
  await button('New reply from support').click();
  await expect(page.getByRole('log').getByText('可以在账单中查看。')).toBeVisible();
  await button('Minimize chat').click();
  await expect(button('Support')).toBeVisible();
  await page.reload();
  await button('Support').click();
  await expect(page.getByRole('log').getByText(answer)).toBeVisible();

  const path = api + '/messages';
  expect((await page.request.get(path)).status()).toBe(401);
  const other = { Authorization: 'Bearer ' + otherToken };
  expect((await (await page.request.get(path + '?user_idx=' + userIdx, { headers: other })).json()).data.messages).toEqual([]);
  expect((await (await page.request.get(api + '/status', { headers: other })).json()).data.latestReplyIdx).toBe(0);
  const earlier = await page.request.get(path + '?before=' + idx, { headers });
  expect((await earlier.json()).data.messages.map(m => m.content)).toEqual([text]);
  const conflict = await page.request.post(path, { headers, data: { ...writes[0], content: 'changed' } });
  expect(conflict.status()).toBe(409);
  const invalid = await page.request.post(origin + '/api/v1/support/replies', { data: { user_idx: userIdx } });
  expect(invalid.status()).toBe(401);
  console.log('Echo: one customer message across a lost receipt and retry, two signed replies, badge, paging, reload and account isolation verified.');
} finally {
  await desk.dispose();
  await browser.close();
}
