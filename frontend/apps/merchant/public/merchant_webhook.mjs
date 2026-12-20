// Merchant server example for one merchant and environment per database.
// Pass the original request Buffer and Node IncomingMessage.headers. Reject
// oversized bodies at ingress. Pin the verification settings outside the request.
import { createHash, createPublicKey, verify } from 'node:crypto';

export function verifyWebhook(raw, headers, expected, now = Date.now()) {
  const stamp = headers['dexwallet-timestamp'], signature = headers['dexwallet-signature'];
  if (!Buffer.isBuffer(raw) || typeof stamp !== 'string' || !/^[1-9]\d{0,11}$/.test(stamp)
    || Math.abs(now - Number(stamp) * 1000) > 300_000 || typeof signature !== 'string') {
    throw new Error('Missing or stale webhook signature');
  }
  const key = createPublicKey({ format: 'der', type: 'spki', key: Buffer.from(expected.publicKey, 'base64') });
  const input = Buffer.concat([Buffer.from(stamp + '\n'), raw]);
  const sig = Buffer.from(signature, 'base64');
  if (key.asymmetricKeyType !== 'ed25519' || signature !== sig.toString('base64') || !verify(null, input, key, sig)) {
    throw new Error('Invalid webhook signature');
  }
  const event = JSON.parse(raw.toString('utf8'));
  if (!expected.merchantIdx || !expected.audience || event.merchantIdx !== expected.merchantIdx
    || event.audience !== expected.audience || !event.eventIdx || typeof event.eventIdx !== 'string'
    || !(event.version === 1 && ['webhook.test', 'payment.paid'].includes(event.type)
      || event.version === 2 && event.type === 'payment.refunded')) {
    throw new Error('Unexpected merchant, environment or event');
  }
  return event;
}

// Node 24 DatabaseSync (node:sqlite). When creating an order, save its identifiers
// and exact USD amount here from your trusted order data, before sharing the QR.
export function initialize(db) {
  db.exec(`CREATE TABLE IF NOT EXISTS orders (
    order_no TEXT PRIMARY KEY, order_idx TEXT UNIQUE NOT NULL, amount_usd TEXT NOT NULL,
    version INTEGER NOT NULL DEFAULT 0, payment_idx TEXT UNIQUE);
  CREATE TABLE IF NOT EXISTS refunds (order_no TEXT PRIMARY KEY, refund_idx TEXT UNIQUE NOT NULL);
  CREATE TABLE IF NOT EXISTS accepted_events (event_idx TEXT PRIMARY KEY, digest TEXT NOT NULL);
  CREATE TABLE IF NOT EXISTS fulfillment_jobs (order_no TEXT PRIMARY KEY, payment_idx TEXT UNIQUE NOT NULL);`);
}

// Call inside a transaction. Never use a browser redirect as a paid order.
function applyPayment(db, orderNo, idx, amount, paymentIdx, version, refundIdx) {
  if (![orderNo, idx, amount, paymentIdx].every(v => typeof v === 'string' && v)) throw new Error('Incomplete payment');
  const row = db.prepare('SELECT * FROM orders WHERE order_no = ?').get(orderNo);
  if (!row || row.order_idx !== idx || row.amount_usd !== amount) throw new Error('Payment does not match local order');
  if (row.payment_idx && row.payment_idx !== paymentIdx) throw new Error('Conflicting payment');
  if (version === 2 && (typeof refundIdx !== 'string' || !refundIdx)) throw new Error('Missing refund');
  if (row.version > version) return;
  if (row.version === version) {
    if (version === 2 && db.prepare('SELECT refund_idx FROM refunds WHERE order_no = ?').get(orderNo)?.refund_idx !== refundIdx) {
      throw new Error('Conflicting refund');
    }
    return;
  }
  db.prepare('UPDATE orders SET version = ?, payment_idx = ? WHERE order_no = ?').run(version, paymentIdx, orderNo);
  if (version === 2) {
    db.prepare('INSERT INTO refunds VALUES (?, ?)').run(orderNo, refundIdx);
    // Only jobs still waiting in this local queue can be withdrawn.
    db.prepare('DELETE FROM fulfillment_jobs WHERE order_no = ?').run(orderNo);
    return;
  }
  db.prepare('INSERT INTO fulfillment_jobs VALUES (?, ?)').run(orderNo, paymentIdx);
}

function transaction(db, fn) {
  db.exec('BEGIN IMMEDIATE');
  try { fn(); db.exec('COMMIT'); }
  catch (error) { db.exec('ROLLBACK'); throw error; }
}

// Respond with HTTP 200 and this JSON only after commit. On error, return a
// non-2xx response. Deliver jobs separately using order_no as the idempotency key.
export function receive(db, raw, headers, expected) {
  const event = verifyWebhook(raw, headers, expected);
  const digest = createHash('sha256').update(raw).digest('hex');
  transaction(db, () => {
    const seen = db.prepare('SELECT digest FROM accepted_events WHERE event_idx = ?').get(event.eventIdx);
    if (seen) {
      if (seen.digest !== digest) throw new Error('Conflicting event');
      return;
    }
    if (event.type !== 'webhook.test') {
      if (event.unit !== 'USD') throw new Error('Unexpected currency');
      applyPayment(db, event.orderNo, event.orderIdx, event.amount, event.paymentIdx, event.version, event.refundIdx);
    }
    db.prepare('INSERT INTO accepted_events VALUES (?, ?)').run(event.eventIdx, digest);
  });
  return { eventIdx: event.eventIdx };
}

// Match the original asset precision and refund rate without using floating point.
function fullRefund(order) {
  const combined = order.paidMethod === 'combined';
  const { refundBalanceUsd, refundChainUsd } = order;
  if (combined) {
    const amounts = [refundBalanceUsd, refundChainUsd, order.refundAmountUsd, order.amountUsd];
    if (!amounts.every(v => typeof v === 'string' && /^\d+\.\d{2}$/.test(v))) return false;
    const [balance, chain, total, paid] = amounts.map(v => BigInt(v.replace('.', '')));
    if (balance <= 0n || balance >= paid || balance + chain !== total) return false;
    if (order.refundTon !== undefined || order.refundTonUsdt !== undefined) {
      if (order.refundUsdPerTestUsdt !== undefined || order.testUsdtRefundAssetId !== undefined ||
          (order.refundTon !== undefined && (order.refundFundingCapTon !== undefined || order.refundFundingTon !== undefined)) ||
          order.refundFundingCapSol !== undefined || order.refundChargedFundingUsd !== undefined) return false;
    } else if (order.refundEth !== undefined || order.refundUsdPerEth !== undefined) {
      if ((order.refundUsdc === undefined) !== (order.refundUsdPerUsdc === undefined) ||
          order.refundUsdPerTestUsdt !== undefined || order.testUsdtRefundAssetId !== undefined ||
          order.refundFundingCapSol !== undefined || order.refundChargedFundingUsd !== undefined) return false;
    } else {
      if (order.refundUsdPerEth !== undefined || (order.refundSol === undefined && order.refundUsdc === undefined && order.refundTestUsdt === undefined) ||
          typeof order.refundUsdPerSol !== 'string' || !/^\d+(?:\.\d+)?$/.test(order.refundUsdPerSol) || !/[1-9]/.test(order.refundUsdPerSol) ||
          (order.refundUsdc === undefined) !== (order.refundUsdPerUsdc === undefined) ||
          (order.refundTestUsdt === undefined) !== (order.refundUsdPerTestUsdt === undefined) ||
          (order.refundTestUsdt === undefined) !== (order.testUsdtRefundAssetId === undefined)) return false;
    }
  } else if (refundBalanceUsd !== undefined || refundChainUsd !== undefined) return false;
  const refundAmountUsd = combined ? refundChainUsd : order.refundAmountUsd;
  const { refundTonUsdt, refundTon, refundTonHash, refundEth, refundBaseHash, refundSol, refundUsdc, refundTestUsdt, refundSolSignature } = order;
  const amounts = [refundTonUsdt, refundTon, refundEth, refundSol, refundUsdc, refundTestUsdt].filter(v => v !== undefined);
  // Only an explicit balance payment can complete without an on-chain receipt.
  if (order.paidMethod === 'balance') {
    return refundAmountUsd === order.amountUsd && amounts.length === 0 &&
      [refundTonHash, order.refundTonBodyHash, refundBaseHash, refundSolSignature].every(v => v === undefined) &&
      [order.refundChargedFeeUsd, order.refundChargedFundingUsd].every(v => v === undefined || v === '0.00');
  }
  if ((!combined && order.paidMethod !== 'chain') || amounts.length !== 1) return false;
  const [coin] = amounts;
  const eth = refundEth !== undefined;
  // USDC exists on both networks. Require the payout proof and Gas rate
  // from the same network. baseRefundHash belongs to the payment's change.
  const base = eth || order.refundUsdPerEth !== undefined;
  const jetton = refundTonUsdt !== undefined;
  const ton = jetton || refundTon !== undefined;
  if (!jetton && order.refundTonUsdPerUsdt !== undefined) return false;
  if (ton) {
    if (base || refundBaseHash !== undefined || refundSolSignature !== undefined || order.refundUsdPerSol !== undefined ||
        order.refundUsdPerUsdc !== undefined || order.refundUsdPerTestUsdt !== undefined ||
        typeof order.refundUsdPerTon !== 'string' || !/^\d+(?:\.\d+)?$/.test(order.refundUsdPerTon) || !/[1-9]/.test(order.refundUsdPerTon) ||
        refundTonHash === order.tonReceiptHash || refundTonHash === order.tonDispatchHash ||
        typeof refundTonHash !== 'string' || !/^[0-9a-f]{64}$/.test(refundTonHash) ||
        refundTonHash === order.refundTonBodyHash || refundTonHash === order.tonChangeReceiveHash) return false;
  } else if (refundTonHash !== undefined || order.refundUsdPerTon !== undefined || order.refundTonBodyHash !== undefined) return false;
  if (base) {
    if ((!eth && refundUsdc === undefined) || refundSolSignature !== undefined || order.refundUsdPerSol !== undefined ||
        refundBaseHash === order.baseRefundHash || refundBaseHash === order.baseHash ||
        typeof refundBaseHash !== 'string' || !/^0x[0-9a-f]{64}$/.test(refundBaseHash) ||
        typeof order.refundUsdPerEth !== 'string' || !/^\d+(?:\.\d+)?$/.test(order.refundUsdPerEth) ||
        !/[1-9]/.test(order.refundUsdPerEth)) return false;
  } else if (refundBaseHash !== undefined) return false;
  const price = jetton ? order.refundTonUsdPerUsdt : ton ? order.refundUsdPerTon : eth ? order.refundUsdPerEth : refundSol !== undefined ? order.refundUsdPerSol :
    refundUsdc !== undefined ? order.refundUsdPerUsdc : order.refundUsdPerTestUsdt;
  if (refundTestUsdt !== undefined && !/^solana-devnet:usdt:[1-9A-HJ-NP-Za-km-z]{32,44}$/.test(order.testUsdtRefundAssetId)) return false;
  if (![coin, ton ? refundTonHash : base ? refundBaseHash : refundSolSignature, price, refundAmountUsd].every(v => typeof v === 'string' && v)) return false;
  if (!/^\d+(?:\.\d+)?$/.test(coin) || !/^\d+(?:\.\d+)?$/.test(price) || !/^\d+\.\d{2}$/.test(refundAmountUsd)) return false;
  const precision = eth ? 18 : refundTon !== undefined || refundSol !== undefined ? 9 : 6;
  const [whole, fraction = ''] = coin.split('.');
  if (fraction.length > precision) return false;
  const [rate, decimals = ''] = price.split('.');
  const atoms = BigInt(whole + fraction.padEnd(precision, '0'));
  const cents = atoms * BigInt(rate + decimals) / (10n ** BigInt(precision - 2 + decimals.length));
  return cents > 0n && cents === BigInt(refundAmountUsd.replace('.', ''));
}

// Only pass a response obtained directly by your own backend from the signed
// GET /v1/merchant-api/orders/:orderNo request. A refunded order retains its original paid state.
export function reconcile(db, order) {
  if (order.state !== 'paid') return;
  const refunded = order.refundState === 'refunded';
  const version = order.eventVersion ?? 1;
  if (version !== (refunded ? 2 : 1) || (refunded && !fullRefund(order))) {
    throw new Error('Unexpected order version or refund amount');
  }
  transaction(db, () => applyPayment(db, order.orderNo, order.idx, order.amountUsd, order.paymentIdx, version, order.refundIdx));
}
