// Opt-in TestProductSessionHTTP fixture. Only this Node driver has agent credentials.
import { readFileSync } from 'node:fs';
import { chromium, expect, request } from '@playwright/test';

const { origin, launch, otherToken, echo, agent, control } = JSON.parse(readFileSync(0, 'utf8'));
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
  page.on('request', req => {
    if (req.url() === api + '/messages' && req.method() === 'POST') writes.push(req.postDataJSON());
  });
  await page.route(api + '/messages', async route => {
    if (route.request().method() !== 'POST') return route.continue();
    const stored = await route.fetch();
    expect(stored.status()).toBe(200);
    await route.abort('connectionreset');
  });
  await button('Send message').click();
  const retry = button('Retry sending');
  await expect(retry).toBeVisible();
  await page.unroute(api + '/messages');
  await retry.click();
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
  const latestReply = async () => {
    const status = await page.request.get(api + '/status', { headers });
    return (await status.json()).data.latestReplyIdx;
  };
  const history = async () => (await (await desk.get(messages)).json()).messages;

  // The original reply is already visible in history, but its callback has
  // failed. Stop the real Echo process while its delivery is still pending.
  await expect.poll(async () => (await history()).at(-1)).toMatchObject({
    idx, delivery: 'pending', last_error: 'HTTP 503',
  });
  expect(await latestReply()).toBe(0);
  const saved = await page.request.get(api + '/messages', { headers });
  expect((await saved.json()).data.messages.at(-1)).toMatchObject({ idx, content: answer });
  expect((await desk.post(control + '/stop')).ok()).toBe(true);
  await button('Minimize chat').click();
  await button('Support').click();
  await expect(page.getByText('Could not refresh the conversation.', { exact: false })).toBeVisible();
  await expect(page.getByRole('log').getByText(text)).toHaveCount(1);
  const followup = '请告诉我在哪里查看。';
  await input.fill(followup);
  const failed = page.waitForResponse(r => r.url() === api + '/messages' && r.request().method() === 'POST');
  await button('Send message').click();
  expect((await failed).status()).toBe(503);
  await expect(input).toHaveValue(followup);
  await expect(button('Refresh conversation')).toBeVisible();
  await expect(retry).toBeEnabled();

  expect((await desk.post(control + '/restart')).ok()).toBe(true);
  await expect.poll(latestReply, { timeout: 16000 }).toBe(idx);
  await expect.poll(async () => (await history()).at(-1)).toMatchObject({ idx, delivery: 'delivered' });
  await expect(page.getByRole('log').getByText(answer)).toBeVisible({ timeout: 9000 });
  await retry.click();
  await expect(input).toHaveValue('');
  expect(writes).toHaveLength(4);
  expect(writes[2]).toEqual(writes[3]);
  expect(writes[2].messageIdx).not.toBe(writes[0].messageIdx);
  expect((await history()).map(m => m.content)).toEqual([text, answer, followup]);
  await button('Minimize chat').click();
  const second = await desk.post(messages, { data: { message_idx: 'answer-2', content: '可以在账单中查看。' } });
  expect(second.ok()).toBe(true);
  const last = await second.json();
  const resolved = await desk.post('/api/agent/conversations/' + conversation.idx + '/status', {
    data: { resolved: true, last_idx: last.idx },
  });
  expect(resolved.ok()).toBe(true);
  await expect(button('New reply from support')).toBeVisible({ timeout: 25000 });
  await button('New reply from support').click();
  await expect(page.getByRole('log').getByText('可以在账单中查看。')).toBeVisible();
  await expect(page.getByText('Resolved. Send a message to reopen.')).toBeVisible();
  await input.fill('还想咨询一个问题。');
  await button('Send message').click();
  await expect(input).toHaveValue('');
  await expect(page.getByText('Resolved. Send a message to reopen.')).toHaveCount(0);
  const reopened = await (await desk.get('/api/agent/inbox')).json();
  expect(reopened.conversations).toHaveLength(1);
  expect(reopened.conversations[0]).toMatchObject({ idx: conversation.idx, resolved: false });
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
  console.log('Echo: lost receipt, pending webhook across a process restart, offline retry, badge, resolved/reopened history and account isolation verified.');
} finally {
  await desk.dispose();
  await browser.close();
}
