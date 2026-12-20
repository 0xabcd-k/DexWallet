import assert from 'node:assert/strict';
import { generateKeyPairSync, sign } from 'node:crypto';
import { DatabaseSync } from 'node:sqlite';
import { test } from 'node:test';
import { initialize, receive, reconcile } from '../apps/merchant/public/merchant_webhook.mjs';

const { publicKey, privateKey } = generateKeyPairSync('ed25519');
const expected = { publicKey: publicKey.export({ type: 'spki', format: 'der' }).toString('base64'), merchantIdx: 'shop', audience: 'local:merchant_webhook' };
const event = { merchantIdx: expected.merchantIdx, audience: expected.audience, eventIdx: 'event1', type: 'payment.paid',
  version: 1, createdAt: Date.now(), orderIdx: 'order1', orderNo: 'book', paymentIdx: 'payment1', amount: '12.30', unit: 'USD' };
const order = { idx: event.orderIdx, orderNo: event.orderNo, paymentIdx: event.paymentIdx, amountUsd: event.amount, state: 'paid', paidMethod: 'balance' };

function signed(overrides, secondsAgo = 0) {
  const raw = Buffer.from(JSON.stringify({ ...event, ...overrides }));
  const stamp = String(Math.floor(Date.now() / 1000) - secondsAgo);
  const sig = sign(null, Buffer.concat([Buffer.from(stamp + '\n'), raw]), privateKey);
  return [raw, { 'dexwallet-timestamp': stamp, 'dexwallet-signature': sig.toString('base64') }, expected];
}
function setup(t) {
  const db = new DatabaseSync(':memory:');
  t.after(() => db.close());
  initialize(db);
  db.prepare('INSERT INTO orders(order_no, order_idx, amount_usd) VALUES (?, ?, ?)').run(order.orderNo, order.idx, order.amountUsd);
  return db;
}
for (const first of ['callback', 'query']) {
  test('one fulfillment job with ' + first + ' first', t => {
    const db = setup(t);
    if (first === 'query') reconcile(db, order);
    assert.deepEqual(receive(db, ...signed()), { eventIdx: event.eventIdx });
    assert.deepEqual(receive(db, ...signed({}, 60)), { eventIdx: event.eventIdx });
    reconcile(db, order);
    receive(db, ...signed({ eventIdx: 'another' }));
    assert.throws(() => receive(db, ...signed({ eventIdx: 'another', paymentIdx: 'conflict' })));
    assert.throws(() => reconcile(db, { ...order, paymentIdx: 'conflict' }));
    assert.equal(db.prepare('SELECT count(*) AS n FROM fulfillment_jobs').get().n, 1);
  });
}
test('bad input never acknowledged or queued', t => {
  const db = setup(t);
  const [raw, headers] = signed();
  assert.throws(() => receive(db, Buffer.concat([raw, Buffer.from(' ')]), headers, expected));
  assert.throws(() => receive(db, ...signed({}, 360)));
  for (const change of [{ merchantIdx: 'other' }, { audience: 'other' }, { orderIdx: 'other' }, { type: 'unknown' }, { amount: '12.31' }, { unit: 'EUR' }, { version: 2 }]) {
    assert.throws(() => receive(db, ...signed(change)));
  }
  assert.equal(db.prepare('SELECT count(*) AS n FROM accepted_events').get().n, 0);
  reconcile(db, { ...order, state: 'open' });
  receive(db, ...signed({ type: 'webhook.test', eventIdx: 'test' }));
  db.exec('UPDATE orders SET version = 2');
  receive(db, ...signed());
  assert.equal(db.prepare('SELECT count(*) AS n FROM fulfillment_jobs').get().n, 0);
});

for (const first of ['payment', 'refund', 'query']) {
  test('a refund prevents delayed fulfillment with ' + first + ' first', t => {
    const db = setup(t);
    const refund = { type: 'payment.refunded', eventIdx: 'returned', version: 2, refundIdx: 'r1' };
    const refunded = { ...order, refundState: 'refunded', refundAmountUsd: order.amountUsd, refundIdx: 'r1', eventVersion: 2 };
    if (first === 'payment') receive(db, ...signed());
    if (first === 'query') reconcile(db, refunded);
    assert.deepEqual(receive(db, ...signed(refund)), { eventIdx: refund.eventIdx });
    receive(db, ...signed());
    reconcile(db, order);
    reconcile(db, refunded);
    assert.throws(() => receive(db, ...signed({ ...refund, eventIdx: 'conflict', refundIdx: 'r2' })));
    assert.throws(() => reconcile(db, { ...refunded, refundAmountUsd: '0.01' }));
    assert.equal(db.prepare('SELECT version FROM orders').get().version, 2);
    assert.equal(db.prepare('SELECT count(*) AS n FROM fulfillment_jobs').get().n, 0);
    assert.equal(db.prepare('SELECT count(*) AS n FROM refunds').get().n, 1);
  });
}

test('invalid refund routes leave a paid order and the pending job untouched', t => {
  const db = setup(t);
  reconcile(db, order);
  const refund = { ...order, refundState: 'refunded', refundAmountUsd: order.amountUsd, refundIdx: 'r1', eventVersion: 2 };
  const eth = { refundEth: '0.005125', refundUsdPerEth: '2400' };
  for (const change of [{ paidMethod: undefined }, { paidMethod: 'unknown', ...eth }, eth,
    { refundSolSignature: 'wrong' }, { refundBaseHash: '0x' + 'a'.repeat(64) }, { refundTonHash: 'b'.repeat(64) },
    { refundChargedFeeUsd: '0.01' }, { paidMethod: 'chain', ...eth }, { paidMethod: 'combined', ...eth }]) {
    assert.throws(() => reconcile(db, { ...refund, ...change }), /Unexpected order/);
  }
  assert.equal(db.prepare('SELECT version FROM orders').get().version, 1);
  assert.equal(db.prepare('SELECT count(*) AS n FROM fulfillment_jobs').get().n, 1);
  assert.equal(db.prepare('SELECT count(*) AS n FROM refunds').get().n, 0);
});

test('SOL refunds reconcile the merchant FX debit without changing the paid order amount', t => {
  const db = setup(t);
  const refund = { ...order, paidMethod: 'chain', refundState: 'refunded', refundIdx: 'sol-r1', eventVersion: 2,
    refundAmountUsd: '12.00', refundUsdPerSol: '120.09', refundSol: '0.1', refundSolSignature: 'confirmed' };
  for (const change of [{ refundSolSignature: '' }, { refundSol: '0.11' }, { refundAmountUsd: order.amountUsd }, { amountUsd: '12.00' }]) {
    assert.throws(() => reconcile(db, { ...refund, ...change }));
  }
  reconcile(db, refund);
  receive(db, ...signed({ type: 'payment.refunded', eventIdx: 'returned', version: 2, refundIdx: 'sol-r1' }));
  receive(db, ...signed());
  assert.equal(db.prepare('SELECT count(*) AS n FROM refunds').get().n, 1);
  assert.equal(db.prepare('SELECT count(*) AS n FROM fulfillment_jobs').get().n, 0);
});

test('combined refund adds the free balance share to the revalued SOL principal exactly once', t => {
  const db = setup(t);
  const refund = { ...order, paidMethod: 'combined', refundState: 'refunded', refundIdx: 'split-r1', eventVersion: 2,
    refundBalanceUsd: '2.30', refundChainUsd: '12.00', refundAmountUsd: '14.30',
    refundUsdPerSol: '120.09', refundSol: '0.1', refundSolSignature: 'returned' };
  for (const change of [{ refundBalanceUsd: undefined }, { refundBalanceUsd: '2.301' }, { refundChainUsd: undefined },
    { refundAmountUsd: order.amountUsd }, { refundSol: '0.11' }, { refundSolSignature: '' }, { paidMethod: 'chain' },
    { refundBalanceUsd: '0.00', refundAmountUsd: '12.00' }, { refundBalanceUsd: '12.30', refundAmountUsd: '24.30' },
    { refundSol: undefined, refundTestUsdt: '12', refundUsdPerTestUsdt: '1' }]) {
    assert.throws(() => reconcile(db, { ...refund, ...change }));
  }
  reconcile(db, refund);
  receive(db, ...signed({ type: 'payment.refunded', eventIdx: 'returned', version: 2, refundIdx: refund.refundIdx }));
  assert.equal(db.prepare('SELECT count(*) AS n FROM refunds').get().n, 1);
});

test('combined USDC refund keeps both SOL costs outside the refund principal', t => {
  const db = setup(t);
  const refund = { ...order, paidMethod: 'combined', refundState: 'refunded', refundIdx: 'split-usdc', eventVersion: 2,
    refundBalanceUsd: '2.30', refundChainUsd: '10.41', refundAmountUsd: '12.71',
    refundUsdPerSol: '2000', refundUsdPerUsdc: '1.01', refundUsdc: '10.310001', refundSolSignature: 'returned',
    refundChargedFeeUsd: '0.01', refundChargedFundingUsd: '1.50' };
  for (const change of [{ refundUsdPerSol: undefined }, { refundUsdPerSol: '0' }, { refundUsdPerUsdc: undefined },
    { refundBalanceUsd: '2.29' }, { refundAmountUsd: '14.22' }, { refundUsdc: '10.33' }, { refundSolSignature: '' },
    { refundUsdPerEth: '2000', refundBaseHash: '0x' + 'a'.repeat(64), refundSolSignature: undefined, refundUsdPerSol: undefined }]) {
    assert.throws(() => reconcile(db, { ...refund, ...change }));
  }
  receive(db, ...signed({ type: 'payment.refunded', eventIdx: 'returned', version: 2, refundIdx: refund.refundIdx }));
  reconcile(db, refund);
  assert.equal(db.prepare('SELECT count(*) AS n FROM refunds').get().n, 1);
});

test('USDC refund reconciles the six-decimal principal at the USDC rate only', t => {
  const db = setup(t);
  const refund = { ...order, paidMethod: 'chain', refundState: 'refunded', refundIdx: 'usdc-r1', eventVersion: 2,
    refundAmountUsd: '10.41', refundUsdPerSol: '2000', refundUsdPerUsdc: '1.01', refundUsdc: '10.310001', refundSolSignature: 'confirmed' };
  for (const change of [{ refundUsdPerUsdc: undefined }, { refundSol: '0.005205' }, { refundSolSignature: '' },
    { refundUsdc: '10.3100011' }, { refundAmountUsd: '10.42' }]) {
    assert.throws(() => reconcile(db, { ...refund, ...change }));
  }
  reconcile(db, refund);
  receive(db, ...signed({ type: 'payment.refunded', eventIdx: 'returned', version: 2, refundIdx: 'usdc-r1' }));
  assert.equal(db.prepare('SELECT count(*) AS n FROM refunds').get().n, 1);
  assert.equal(db.prepare('SELECT count(*) AS n FROM fulfillment_jobs').get().n, 0);
});

for (const combined of [false, true]) test((combined ? 'combined' : 'pure') + ' test USDT refunds use one original asset and its own rate', t => {
  const db = setup(t);
  const refund = { ...order, paidMethod: combined ? 'combined' : 'chain', refundState: 'refunded', refundIdx: 'test-r1', eventVersion: 2,
    testUsdtRefundAssetId: 'solana-devnet:usdt:2ydN2Tr1FhRmJJcdqATsFCq5Q1t43bfRQD5tKfSxL7d5',
    ...(combined && { refundBalanceUsd: '2.30', refundChainUsd: '10.40' }),
    refundAmountUsd: combined ? '12.70' : '10.40', refundUsdPerSol: '2000', refundUsdPerTestUsdt: '1.02', refundTestUsdt: '10.205', refundSolSignature: 'confirmed' };
  for (const change of [{ refundUsdPerTestUsdt: undefined }, { refundUsdc: '10.205' }, { refundSolSignature: '' },
    { testUsdtRefundAssetId: undefined }, { testUsdtRefundAssetId: 'solana-devnet:usdc' }, { refundTestUsdt: '10.2050001' }, { refundAmountUsd: '10.41' }]) {
    assert.throws(() => reconcile(db, { ...refund, ...change }));
  }
  if (combined) {
    for (const change of [{ refundUsdPerSol: undefined }, { refundUsdPerUsdc: '1' }, { refundBalanceUsd: undefined },
      { refundChainUsd: '10.41', refundAmountUsd: '12.71' }, { refundAmountUsd: '10.40' }]) {
      assert.throws(() => reconcile(db, { ...refund, ...change }));
    }
  }
  reconcile(db, refund);
  receive(db, ...signed({ type: 'payment.refunded', eventIdx: 'returned', version: 2, refundIdx: 'test-r1' }));
  assert.equal(db.prepare('SELECT count(*) AS n FROM refunds').get().n, 1);
  assert.equal(db.prepare('SELECT count(*) AS n FROM fulfillment_jobs').get().n, 0);
});

test('Base ETH reconciles only the full refund principal, independent of A07 change', t => {
  const db = setup(t);
  const refund = { ...order, paidMethod: 'chain', refundState: 'refunded', refundIdx: 'eth-r1', eventVersion: 2,
    refundAmountUsd: '12.00', refundUsdPerEth: '2400', refundEth: '0.005000000000000001', refundBaseHash: '0x' + 'a'.repeat(64) };
  for (const change of [{ refundBaseHash: undefined, baseRefundHash: refund.refundBaseHash }, { refundBaseHash: '0xab' },
    { refundSolSignature: 'other' }, { refundSol: '0.1' }, { refundEth: '0.0050000000000000001' },
    { refundUsdPerEth: '2000' }, { refundAmountUsd: '12.01' }]) {
    assert.throws(() => reconcile(db, { ...refund, ...change }));
  }
  reconcile(db, refund);
  receive(db, ...signed({ type: 'payment.refunded', eventIdx: 'returned', version: 2, refundIdx: 'eth-r1' }));
  assert.equal(db.prepare('SELECT count(*) AS n FROM refunds').get().n, 1);
  assert.equal(db.prepare('SELECT count(*) AS n FROM fulfillment_jobs').get().n, 0);
});

test('combined Base ETH reconciles USD and ETH principal at the locked rate only with a separate refund hash', t => {
  const db = setup(t);
  const refund = { ...order, paidMethod: 'combined', refundState: 'refunded', refundIdx: 'eth-mix', eventVersion: 2,
    refundBalanceUsd: '2.30', refundChainUsd: '12.00', refundAmountUsd: '14.30', refundUsdPerEth: '2400',
    refundEth: '0.005000000000000001', refundBaseHash: '0x' + 'a'.repeat(64), baseRefundHash: '0x' + 'c'.repeat(64) };
  for (const change of [{ refundBaseHash: refund.baseRefundHash }, { baseHash: refund.refundBaseHash },
    { refundBaseHash: undefined }, { refundBalanceUsd: undefined },
    { refundChainUsd: '11.99', refundAmountUsd: '14.29' }, { refundAmountUsd: '12.00' }, { refundUsdPerEth: '2000' },
    { refundUsdPerSol: '120' }, { refundSolSignature: 'other' }, { refundUsdPerUsdc: '1' },
    { refundUsdc: '12', refundUsdPerUsdc: '1' }]) {
    assert.throws(() => reconcile(db, { ...refund, ...change }));
  }
  reconcile(db, refund);
  receive(db, ...signed({ type: 'payment.refunded', eventIdx: 'returned', version: 2, refundIdx: refund.refundIdx }));
  assert.equal(db.prepare('SELECT count(*) AS n FROM refunds').get().n, 1);
  assert.equal(db.prepare('SELECT count(*) AS n FROM fulfillment_jobs').get().n, 0);
});

for (const combined of [false, true]) test(combined ?
  'combined Base USDC reconciles both principal amounts and excludes ETH Gas and change' :
  'Base USDC refund verifies the original token amount separately from change and ETH Gas', t => {
  const db = setup(t);
  const refund = { ...order, paidMethod: combined ? 'combined' : 'chain', refundState: 'refunded', refundIdx: 'base-usdc-r1', eventVersion: 2,
    ...(combined && { refundBalanceUsd: '2.30', refundChainUsd: '12.54', refundChargedFeeUsd: '0.03' }),
    refundAmountUsd: combined ? '14.84' : '12.54', refundUsdPerEth: '2400', refundUsdPerUsdc: '1.02', refundUsdc: '12.300001',
    refundBaseHash: '0x' + 'b'.repeat(64), baseRefundHash: '0x' + 'c'.repeat(64) };
  for (const change of [{ refundBaseHash: undefined }, { refundBaseHash: '0xab' }, { refundSolSignature: 'wrong chain' },
    { refundUsdPerSol: '2000' }, { refundUsdPerEth: undefined }, { refundUsdPerEth: '0' }, { refundUsdPerUsdc: undefined },
    { refundUsdc: '12.3000001' }, { refundEth: '0.01' }, { refundAmountUsd: '12.55' }]) {
    assert.throws(() => reconcile(db, { ...refund, ...change }));
  }
  if (combined) {
    for (const change of [{ refundBalanceUsd: undefined }, { refundBalanceUsd: '2.31' }, { refundChainUsd: undefined },
      { refundChainUsd: '12.57', refundAmountUsd: '14.87' }, { refundBaseHash: refund.baseRefundHash },
      { refundChargedFundingUsd: '1.00' }, { refundFundingCapSol: '0.002' }, { refundUsdPerUsdc: '1' }]) {
      assert.throws(() => reconcile(db, { ...refund, ...change }));
    }
  }
  reconcile(db, refund);
  receive(db, ...signed({ type: 'payment.refunded', eventIdx: 'returned', version: 2, refundIdx: refund.refundIdx }));
  assert.equal(db.prepare('SELECT count(*) AS n FROM refunds').get().n, 1);
  assert.equal(db.prepare('SELECT count(*) AS n FROM fulfillment_jobs').get().n, 0);
});

test('TON refund requires the wallet receipt and locks the original nanoton principal', t => {
  const db = setup(t);
  const refund = { ...order, paidMethod: 'chain', refundState: 'refunded', refundIdx: 'ton-r1', eventVersion: 2,
    refundAmountUsd: '10.00', refundUsdPerTon: '1000', refundTon: '0.010000001', refundTonHash: 'a'.repeat(64),
    refundTonBodyHash: 'b'.repeat(64), tonChangeReceiveHash: 'c'.repeat(64) };
  for (const change of [{ refundTonHash: undefined }, { refundTonHash: refund.refundTonBodyHash },
    { refundTonHash: refund.tonChangeReceiveHash }, { refundSolSignature: 'other' }, { refundEth: '0.1' },
    { refundTon: '0.0100000001' }, { refundUsdPerTon: '1250' }, { refundAmountUsd: '10.01' }]) {
    assert.throws(() => reconcile(db, { ...refund, ...change }));
  }
  reconcile(db, refund);
  receive(db, ...signed({ type: 'payment.refunded', eventIdx: 'returned', version: 2, refundIdx: 'ton-r1' }));
  assert.equal(db.prepare('SELECT count(*) AS n FROM refunds').get().n, 1);
  assert.equal(db.prepare('SELECT count(*) AS n FROM fulfillment_jobs').get().n, 0);
});

test('combined TON uses the wallet principal and the balance credit, excluding Gas and change', t => {
  const db = setup(t);
  const refund = { ...order, paidMethod: 'combined', refundState: 'refunded', refundIdx: 'ton-mix', eventVersion: 2,
    refundBalanceUsd: '2.80', refundChainUsd: '7.60', refundAmountUsd: '10.40', refundUsdPerTon: '1000',
    refundTon: '0.0076', refundTonHash: 'a'.repeat(64), refundTonBodyHash: 'b'.repeat(64), tonChangeReceiveHash: 'c'.repeat(64) };
  for (const change of [{ refundTonHash: refund.tonChangeReceiveHash }, { refundTonHash: refund.refundTonBodyHash },
    { tonReceiptHash: refund.refundTonHash }, { refundBalanceUsd: undefined }, { refundAmountUsd: '10.95' },
    { refundTon: '0.008848675' }, { refundTon: '0.0076000001' }, { refundAmountUsd: '10.41', refundChainUsd: '7.61' },
    { refundUsdPerEth: '2400' }, { refundUsdPerSol: '120' }, { refundFundingCapTon: '1' }, { refundTonUsdt: '1' }]) {
    assert.throws(() => reconcile(db, { ...refund, ...change }));
  }
  reconcile(db, refund);
  receive(db, ...signed({ type: 'payment.refunded', eventIdx: 'returned', version: 2, refundIdx: refund.refundIdx }));
  assert.equal(db.prepare('SELECT count(*) AS n FROM refunds').get().n, 1);
  assert.equal(db.prepare('SELECT count(*) AS n FROM fulfillment_jobs').get().n, 0);
});

test('TON USDT refund checks six decimals and both rates, excluding payment and change', t => {
  const db = setup(t);
  const refund = { ...order, paidMethod: 'chain', refundState: 'refunded', refundIdx: 'jetton-r1', eventVersion: 2,
    refundAmountUsd: '2.04', refundUsdPerTon: '1000', refundTonUsdPerUsdt: '1.02', refundTonUsdt: '2', refundTonHash: 'a'.repeat(64),
    refundTonBodyHash: 'b'.repeat(64), tonChangeReceiveHash: 'c'.repeat(64), tonReceiptHash: 'd'.repeat(64) };
  for (const change of [{ refundTonHash: refund.tonReceiptHash }, { refundTonHash: refund.tonChangeReceiveHash },
    { refundTonUsdt: '2.0000001' }, { refundTon: '2' }, { refundTestUsdt: '2' }, { refundUsdPerTon: '0' },
    { refundTonUsdPerUsdt: '6.25' }, { refundTonUsdPerUsdt: undefined }, { refundAmountUsd: '2.05' }]) {
    assert.throws(() => reconcile(db, { ...refund, ...change }));
  }
  reconcile(db, refund);
  receive(db, ...signed({ type: 'payment.refunded', eventIdx: 'returned', version: 2, refundIdx: refund.refundIdx }));
  assert.equal(db.prepare('SELECT count(*) AS n FROM refunds').get().n, 1);
  assert.equal(db.prepare('SELECT count(*) AS n FROM fulfillment_jobs').get().n, 0);
});

test('combined TON USDT accepts a separate wallet receipt and a free USD credit once', t => {
  const db = setup(t);
  const refund = { ...order, paidMethod: 'combined', refundState: 'refunded', refundIdx: 'jetton-mix', eventVersion: 2,
    refundBalanceUsd: '3.00', refundChainUsd: '0.01', refundAmountUsd: '3.01', refundUsdPerTon: '1000',
    refundTonUsdPerUsdt: '1.02', refundTonUsdt: '0.016', refundFundingCapTon: '0.00010534', refundFundingTon: '0',
    refundTonHash: 'a'.repeat(64), refundTonBodyHash: 'b'.repeat(64), tonChangeReceiveHash: 'c'.repeat(64), tonReceiptHash: 'd'.repeat(64) };
  for (const change of [{ refundTonHash: refund.tonReceiptHash }, { refundTonHash: refund.tonChangeReceiveHash },
    { refundTonHash: refund.refundTonBodyHash }, { refundChainUsd: undefined }, { refundBalanceUsd: undefined },
    { refundTonUsdt: '0.370944' }, { refundTonUsdt: '0.0160001' }, { refundTon: '0.016' }, { refundUsdPerTon: undefined },
    { refundTonUsdPerUsdt: '6.25' }, { refundAmountUsd: '5.89' }, { refundChainUsd: '0.10', refundAmountUsd: '3.10' },
    { refundFundingCapSol: '0.01' }, { refundUsdPerTestUsdt: '1.02' }]) {
    assert.throws(() => reconcile(db, { ...refund, ...change }));
  }
  reconcile(db, refund);
  reconcile(db, refund);
  receive(db, ...signed({ type: 'payment.refunded', eventIdx: 'returned', version: 2, refundIdx: refund.refundIdx }));
  assert.equal(db.prepare('SELECT count(*) AS n FROM refunds').get().n, 1);
  assert.equal(db.prepare('SELECT count(*) AS n FROM fulfillment_jobs').get().n, 0);
});
