import { test, expect, type Page } from '@playwright/test';
import { envelope, mockAccount, seedSession, userIdx } from './auth-fixture';
const base='http://127.0.0.1:5173';
const original={idx:'03333333333333333',userIdx,amount:'2.00',fee:'0.00',status:'pending_review',reviewReason:'',createdAt:'2026-11-15T00:00:00Z',resolvedAt:''};
async function fixture(page:Page,pro=true){
 await mockAccount(page);await seedSession(page);
 const state={posts:0,key:'',result:{...original},reads:0,available:true,rewards:'3.00'};
 await page.route('**/api/v1/user/reward-transfer-state',route=>{
   state.reads++;
   return route.fulfill({json:envelope({available:state.available,pro,minimumAmount:'2.00',rewardUsd:state.posts?'1.00':state.rewards,pendingUsd:state.posts&&state.result.status==='pending_review'?'2.00':'0.00',fee:'0.00'})});
 });
 await page.route('**/api/v1/user/reward-transfers',route=>{state.posts++;state.key=route.request().postDataJSON().requestKey;return route.fulfill({json:envelope(state.result)});});
 await page.route('**/api/v1/user/reward-transfers?*',route=>route.fulfill({json:envelope({items:[state.result],nextCursor:''})}));
 await page.route(`**/api/v1/user/reward-transfers/${original.idx}`,route=>route.fulfill({json:envelope(state.result)}));
 return state;
}
async function submit(page:Page){await page.getByRole('textbox',{name:'Amount (USD)',exact:true}).fill('2.00');await page.getByRole('button',{name:'Next',exact:true}).click();await page.getByRole('dialog').getByRole('button',{name:'Confirm transfer',exact:true}).click();}
test.use({viewport:{width:390,height:844}});
test('risk review is shown independently from eligibility, then rejection returns rewards',async({page})=>{
 const s=await fixture(page);
 await page.goto(`${base}/#/rewards`);
 const card = page.getByRole('region', { name: 'Withdrawable rewards' });
 await expect(card.getByRole('link')).toHaveCount(0);
 await card.getByRole('button', { name: 'Withdraw', exact: true }).click();
 await submit(page);
 await expect(page).toHaveURL(`${base}/#/reward-transfers/${original.idx}`);
 await expect(page.getByRole('heading',{name:'Awaiting manual review'})).toBeVisible();expect(s.posts).toBe(1);
 await expect(page.getByText('Pro is required to apply.',{exact:true})).toHaveCount(0);
 expect(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth)).toBe(true);
 await expect(page.getByRole('dialog')).toBeHidden();
 await page.screenshot({path:`test-results/reward-review-${test.info().project.name}.png`,fullPage:true});
 await page.getByRole('link', { name: 'Go to home', exact: true }).click();
 await page.getByRole('link', { name: 'Tasks', exact: true }).click();
 await page.getByRole('link', { name: 'Rewards', exact: true }).click();
 s.available = false;
 const reads = s.reads;
 await page.getByRole('link', { name: 'My reward transfers' }).click();
 await page.getByRole('link').filter({hasText: original.idx}).click();
 await expect(page.getByRole('heading',{name:'Awaiting manual review'})).toBeVisible();
 await expect(page.getByText('$2.00', { exact: true })).toBeVisible();
 expect(s.reads).toBe(reads);
 s.result={...s.result,status:'rejected',reviewReason:'Risk review rejected',resolvedAt:'2026-11-15T00:01:00Z'};
 await page.getByRole('button', {name: 'Refresh records'}).click();
 await expect(page.getByRole('heading',{name:'Rejected · Rewards returned'})).toBeVisible();
 await expect(page.getByText('Risk review rejected')).toBeVisible();
 await expect(page.getByRole('link', {name:'Reward records'})).toHaveAttribute('href', '#/records?kind=reward_usd');
 await page.reload();
 await expect(page.getByText('Risk review rejected')).toBeVisible();
 expect(s.posts).toBe(1);
});
test('rapid confirmation submits once and credits the USD balance after the response', async ({ page }) => {
  const s = await fixture(page);
  s.result = { ...original, status:'completed', resolvedAt:'2026-11-15T00:01:00Z' };
  let release!: () => void;
  const held = new Promise<void>(resolve => { release = resolve; });
  await page.route('**/api/v1/user/reward-transfers', async route => {
    await held;
    await route.fallback();
  });
  await page.goto(`${base}/#/reward-transfers`);
  await page.getByRole('textbox', {name:'Amount (USD)'}).fill('2.00');
  await page.getByRole('button', {name:'Next'}).click();
  try {
    await page.getByRole('dialog').getByRole('button', {name:'Confirm transfer'}).dblclick();
    await expect(page.getByRole('status')).toHaveText('Checking your application…');
    await expect(page.getByRole('button', {name:'Retry original application'})).toBeDisabled();
    await expect(page.getByText('+$2.00')).toHaveCount(0);
  } finally { release(); }
  await expect(page.getByRole('heading', {name:'Transferred to USD balance'})).toBeVisible();
  expect(s.posts).toBe(1);
});
test('business eligibility and insufficient rewards disable confirmation',async({page})=>{const s=await fixture(page,false);await page.goto(`${base}/#/reward-transfers`);await page.getByRole('textbox',{name:'Amount (USD)',exact:true}).fill('4');await expect(page.getByRole('button',{name:'Next',exact:true})).toBeDisabled();await expect(page.getByText('Pro is required to apply.',{exact:true})).toBeVisible();await expect(page.getByText('Insufficient available rewards.',{exact:true})).toBeVisible();expect(s.posts).toBe(0);});
test('restricted reward transfers still allow viewing previous applications', async ({ page }) => {
  const state = await fixture(page);
  await page.route('**/api/v1/user/reward-transfer-state', route => route.fulfill({ json: envelope({
    available: true, pro: true, restricted: true, minimumAmount: '2.00', rewardUsd: '3.00', pendingUsd: '2.00', fee: '0.00',
  }) }));
  await page.goto(`${base}/#/reward-transfers`);
  await page.getByRole('textbox', { name: 'Amount (USD)', exact: true }).fill('2.00');
  await expect(page.getByRole('alert')).toContainText('New transactions of this type are restricted');
  await expect(page.getByRole('button', { name: 'Next', exact: true })).toBeDisabled();
  await page.getByRole('link', { name: 'My reward transfers' }).click();
  await expect(page.getByText('Awaiting manual review')).toBeVisible();
  expect(state.posts).toBe(0);
});
test('lost response retains amount and key across reload and lookup miss',async({page})=>{
 const s=await fixture(page);let visible=false;
 await page.route('**/api/v1/user/reward-transfers',route=>{s.posts++;s.key=route.request().postDataJSON().requestKey;return route.abort('failed');});
 await page.route('**/api/v1/user/reward-transfers/by-request/*',route=>{expect(route.request().url()).toContain(s.key);return route.fulfill(visible?{json:envelope(s.result)}:{status:404,json:{code:'NOT_FOUND',message:'Missing',traceId:'test'}});});
 await page.goto(`${base}/#/reward-transfers`);await submit(page);await expect(page.getByRole('button',{name:'Check original application'})).toBeVisible();
 const reads = s.reads;
 s.available = false;
 await page.goto(`${base}/#/rewards`);
 await page.getByRole('button', {name: 'Withdraw', exact: true}).click();
 await expect(page.getByRole('button',{name:'Check original application'})).toBeVisible();
 await page.getByRole('link', {name:'My reward transfers'}).click();
 await page.getByRole('link', {name:/Check original application/}).click();
 await page.reload();
 await page.getByRole('button',{name:'Check original application'}).click();await expect(page.getByRole('button',{name:'Retry original application'})).toBeVisible();expect(s.posts).toBe(1);
 await expect(page.getByText('$2.00', { exact: true })).toBeVisible();
 expect(s.reads).toBe(reads);
 visible=true;await page.getByRole('button',{name:'Check original application'}).click();await expect(page.getByRole('heading',{name:'Awaiting manual review'})).toBeVisible();expect(s.posts).toBe(1);
});
test('admin sees risk evidence and recovers a lost review response',async({page})=>{
 const admin='http://127.0.0.1:5175';const exp=Math.floor(Date.now()/1000)+259200;
 const token=`e30.${Buffer.from(JSON.stringify({iss:'dexwallet_test',aud:['admin-user'],sub:userIdx,auth_version:1,iat:exp-259200,exp})).toString('base64url')}.test-signature`;
 await page.addInitScript(token=>localStorage.setItem('dexwallet:admin:session',JSON.stringify({generation:'admin-test',token})),token);
 const data={transfer:{...original},riskDecision:'review',riskVersion:'local_mock_v1',riskReason:'Low score fixture',reviewerIdx:''};let reviews=0;
 await page.route('**/api/v1/admin/**',route=>{const url=new URL(route.request().url());
  if(url.pathname.endsWith('/current'))return route.fulfill({json:envelope({idx:userIdx,email:'admin@example.com',status:'active',mustChangePassword:false})});
  if(url.pathname.endsWith('/review')){reviews++;data.transfer={...data.transfer,status:'completed',reviewReason:'Reviewed',resolvedAt:'2026-11-15T00:01:00Z'};data.reviewerIdx=userIdx;return route.abort('failed');}
  if(url.pathname.endsWith(`/${original.idx}`))return route.fulfill({json:envelope(data)});
  return route.fulfill({json:envelope({items:[data.transfer],nextCursor:''})});
 });
 await page.goto(`${admin}/reward-transfers`);await page.getByRole('button',{name:'Open application'}).click();await expect(page.getByText('Low score fixture',{exact:false})).toBeVisible();
 await page.getByRole('textbox').fill('Reviewed');await page.getByRole('button',{name:'Approve and credit USD'}).click();await expect(page.getByRole('button',{name:'Retry original decision'})).toBeVisible();
 await expect(page.getByRole('button',{name:'Reject and return rewards'})).toHaveCount(0);
 await page.getByRole('button',{name:'Refresh applications'}).last().click();await expect(page.getByRole('button',{name:'Retry original decision'})).toHaveCount(0);expect(reviews).toBe(1);
});

test('a refusal does not discard an older pending request key',async({page})=>{
 const s=await fixture(page);let calls=0;const keys:string[]=[];
 await page.route('**/api/v1/user/reward-transfers',route=>{calls++;keys.push(route.request().postDataJSON().requestKey);return calls===1?route.abort('failed'):route.fulfill({status:422,json:{code:'INSUFFICIENT_BALANCE',message:'Insufficient',traceId:'test'}});});
 await page.route('**/api/v1/user/reward-transfers/by-request/*',route=>route.fulfill({status:404,json:{code:'NOT_FOUND',message:'Missing',traceId:'test'}}));
 await page.goto(`${base}/#/reward-transfers`);await submit(page);await page.getByRole('button',{name:'Retry original application'}).click();
 await expect(page.getByRole('button',{name:'Retry original application'})).toBeVisible();await page.reload();await page.getByRole('button',{name:'Check original application'}).click();
 await expect(page.getByRole('button',{name:'Retry original application'})).toBeVisible();expect(calls).toBe(2);expect(keys[0]).toBe(keys[1]);expect(s.posts).toBe(0);
});


test('the rewards card checks current eligibility only on demand and leaves history accessible', async ({ page }) => {
  const s = await fixture(page, false);
  s.rewards = '0.75';
  await page.addInitScript(() => localStorage.setItem('dexwallet:user:language', 'zh-CN'));
  await page.goto(`${base}/#/rewards`);
  const withdraw = page.getByRole('button', { name: '提现', exact: true });
  await expect(withdraw).toBeVisible();
  expect(s.reads).toBe(0);
  await expect(page.getByText('提现条件')).not.toBeVisible();
  await withdraw.click();
  const modal = page.getByRole('dialog', { name: '提现条件' });
  await expect(modal).toContainText('需要解锁 Pro');
  await expect(modal).toContainText('还差 $1.25');
  await expect(page).toHaveURL(`${base}/#/rewards`);
  await page.screenshot({ path: `test-results/rt-eligibility-${test.info().project.name}.png` });
  await modal.getByRole('button', { name: '知道了' }).click();
  await expect(modal).toBeHidden();
  await withdraw.click();
  await expect(modal).toBeVisible();
  await page.mouse.click(8, 18);
  await expect(modal).toBeHidden();
  await page.getByRole('link', { name: '提现记录' }).click();
  await expect(page.getByText('待人工审核')).toBeVisible();
  expect(s.reads).toBe(2);
  expect(s.posts).toBe(0);
});

test('confirming the entire balance preserves cents, cancellation posts nothing, and completion links to USD', async ({ page }) => {
  const s = await fixture(page);
  s.rewards = '9007199254740993.09';
  s.result = { ...original, amount: s.rewards, status: 'completed', resolvedAt: '2026-11-15T00:01:00Z' };
  await page.setViewportSize({width: 320, height: 660});
  await page.goto(`${base}/#/reward-transfers`);
  const amount = page.getByRole('textbox', { name: 'Amount (USD)' });
  for (const invalid of ['1.99', '2.001', '2e2', '9007199254740993.10']) {
    await amount.fill(invalid);
    await expect(page.getByRole('button', { name: 'Next' })).toBeDisabled();
  }
  await page.getByRole('button', { name: 'Max' }).click();
  await expect(amount).toHaveValue(s.rewards);
  await page.screenshot({path:`test-results/rt-large-${test.info().project.name}.png`});
  await page.getByRole('button', { name: 'Next' }).click();
  const modal = page.getByRole('dialog');
  await expect(modal).toContainText('$9007199254740993.09');
  await expect(modal).toContainText('My USD balance');
  await expect(modal).toContainText('$0.00');
  const shown = modal.getByText('$9007199254740993.09', { exact: true });
  expect(await shown.evaluate(element => {
    const range = document.createRange();
    range.selectNodeContents(element);
    return range.getClientRects().length === 1 && element.scrollWidth <= element.clientWidth;
  })).toBe(true);
  await page.screenshot({path:`test-results/rt-large-confirm-${test.info().project.name}.png`});
  await modal.getByRole('button', { name: 'Edit amount' }).click();
  await expect(amount).toHaveValue(s.rewards);
  expect(s.posts).toBe(0);
  await page.getByRole('button', { name: 'Next' }).click();
  const sent = page.waitForRequest(req => req.method() === 'POST' && req.url().endsWith('/reward-transfers'));
  await modal.getByRole('button', { name: 'Confirm transfer' }).click();
  expect((await sent).postDataJSON().amount).toBe(s.rewards);
  await expect(page.getByRole('link', { name: 'View USD records' })).toHaveAttribute('href', '#/records?kind=usd_balance');
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  expect(s.posts).toBe(1);
});

test('application history restores its cursor after inspecting a later record and rejects mismatched detail', async ({ page }) => {
  const s = await fixture(page);
  const recent = { ...original, idx:'06666666666666666', amount: '5.00' };
  await page.route('**/api/v1/user/reward-transfers?*', route => {
    const older = new URL(route.request().url()).searchParams.get('before');
    return route.fulfill({json: envelope({ items: [older ? original : recent], nextCursor: older ? '' : recent.idx })});
  });
  await page.goto(`${base}/#/reward-transfer-history`);
  await page.getByRole('button', {name:'Next page'}).click();
  await page.getByRole('link').filter({hasText: original.idx}).click();
  await expect(page.getByRole('heading', { name: 'Awaiting manual review' })).toBeVisible();
  await page.getByRole('link', {name:'Back',exact:true}).click();
  await expect(page).toHaveURL(`${base}/#/reward-transfer-history?before=${recent.idx}`);
  s.result = recent;
  await page.getByRole('link').filter({hasText: original.idx}).click();
  await expect(page.getByRole('alert')).toBeVisible();
  await expect(page.getByText('$5.00')).toHaveCount(0);
  s.result = { ...original, amount:'4.00', status:'completed', resolvedAt:'2026-11-15T00:01:00Z' };
  const refresh = page.waitForResponse(response => response.url().endsWith(original.idx));
  await page.getByRole('button', { name: 'Refresh records' }).click();
  await refresh;
  await expect(page.getByRole('alert')).toBeVisible();
  await expect(page.getByText('+$4.00')).toHaveCount(0);
  expect(s.posts).toBe(0);
});


test('a pending application can be found from rewards and later opens the credited USD ledger', async ({ page }) => {
  const s = await fixture(page);
  await page.addInitScript(() => localStorage.setItem('dexwallet:user:language', 'zh-CN'));
  await page.route('**/api/v1/user/accounts', route => route.fulfill({ json: envelope({ accounts: [
    { kind:'usd_balance', unit:'USD', balance:'0.00', heldBalance:'0.00', totalBalance:'0.00' },
    { kind:'reward_usd', unit:'USD', balance:s.posts ? '1.00' : '3.00', heldBalance:'0.00', totalBalance:s.posts ? '1.00' : '3.00' },
    { kind:'task_points', unit:'POINT', balance:'120', heldBalance:'0', totalBalance:'120' },
  ] }) }));
  await page.goto(`${base}/#/rewards`);
  await page.getByRole('button', { name: '提现', exact: true }).click();
  await page.getByRole('textbox', {name:'转入金额（USD）'}).fill('2');
  await page.screenshot({ path: `test-results/rt-amount-${test.info().project.name}.png` });
  await page.getByRole('button', {name:'下一步'}).click();
  const dialog = page.getByRole('dialog');
  await expect(dialog).toContainText('$2.00');
  await page.screenshot({ path: `test-results/rt-confirm-${test.info().project.name}.png` });
  await dialog.getByRole('button', { name: '确认提现' }).click();
  await expect(page.getByRole('heading', { name: '待人工审核' })).toBeVisible();
  await page.screenshot({ path: `test-results/rt-pending-${test.info().project.name}.png` });
  await page.getByRole('link', { name: '返回', exact: true }).click();
  await expect(page.getByRole('region',{ name: '待提现奖励' })).toContainText('1.00 USD');
  await page.screenshot({ path: `test-results/rt-rewards-${test.info().project.name}.png` });
  await page.getByRole('link', { name:'提现记录' }).click();
  s.result = {...original, status:'completed', reviewReason:'Approved', resolvedAt:'2026-11-15T00:01:00Z'};
  await page.getByRole('link').filter({hasText: original.idx}).click();
  await expect(page.getByRole('heading', { name:'已转入美元余额' })).toBeVisible();
  await expect(page.getByText('+$2.00', {exact:true})).toBeVisible();
  await page.screenshot({ path: `test-results/rt-completed-${test.info().project.name}.png` });
  await page.route('**/api/v1/user/account-entries?*', route => route.fulfill({ json: envelope({
    entries: [{
      idx: 'entry-1', voucherIdx: 'voucher-1', businessIdx: original.idx, businessType: 'reward_transfer',
      action: 'approve', kind: 'usd_balance', unit: 'USD', activity: 'posted', balancePart: 'available',
      direction: 'in', amount: original.amount, balanceAfter: original.amount, createdAt: s.result.resolvedAt,
    }], nextCursor: '',
  }) }));
  await page.getByRole('link', { name:'查看美元账单' }).click();
  await expect(page).toHaveURL(`${base}/#/records?kind=usd_balance`);
  await expect(page.getByRole('article')).toContainText('+2.00 USD');
  await page.getByRole('link', { name: original.idx }).click();
  await expect(page).toHaveURL(`${base}/#/reward-transfers/${original.idx}`);
  await expect(page.getByText('+$2.00', {exact:true})).toBeVisible();
  expect(s.posts).toBe(1);
});

test('Max excludes rewards under review and Back keeps the draft without submitting it', async ({ page }) => {
  const s = await fixture(page);
  await page.setViewportSize({ width: 320, height: 568 });
  await page.route('**/api/v1/user/reward-transfer-state', route => route.fulfill({ json: envelope({
    available: true, pro: true, minimumAmount: '2.00', rewardUsd: '18.60', pendingUsd: '3.50', fee: '0.00',
  }) }));
  await page.goto(`${base}/#/rewards`);
  await page.getByRole('button', { name: 'Withdraw', exact: true }).click();
  const amount = page.getByRole('textbox', { name: 'Amount (USD)' });
  await expect(page.getByText('Awaiting review $3.50')).toBeVisible();
  await page.getByRole('button', { name: 'Max' }).click();
  await expect(amount).toHaveValue('18.60');
  await page.getByRole('button', { name: 'Next' }).click();
  const dialog = page.getByRole('dialog', { name: 'Confirm withdrawal' });
  await expect(dialog).toContainText('$18.60');
  await expect(dialog).toContainText('Withdrawable rewards');
  await expect(dialog).toContainText('My USD balance');
  await expect(dialog).toContainText('$0.00');
  await page.goBack();
  await expect(dialog).toBeHidden();
  await expect(amount).toHaveValue('18.60');
  await expect(page).toHaveURL(`${base}/#/reward-transfers`);
  expect(s.posts).toBe(0);
});
