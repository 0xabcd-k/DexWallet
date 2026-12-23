import { decodeData } from '@dexwallet/api-client';
import type { SolSurplusAccess, SolSurplusItem, SolSurplusListData } from '@dexwallet/api-contract/platform';
import { base58 } from '@scure/base';
import { userRequest } from '../../../api/account';
import { signLocalSolMessage } from './sign-local-sol';

const endpoint = '/v1/user/sol-surplus-returns/';
const states = ['review', 'ready', 'authorized', 'paying', 'fee_review', 'returned', 'residual'];
const seconds = () => Math.floor(Date.now() / 1000);
const validIdx = (value: string) => typeof value === 'string' && /^0\d{16,19}$/.test(value);
const bytes = (value: string, length: number) => typeof value === 'string' && value.length <= 88 && base58.decode(value).length === length;
const atoms = (value: unknown): value is string => typeof value === 'string' && /^(0|[1-9]\d{0,19})$/.test(value) && BigInt(value) <= 0xffffffffffffffffn;

export function displaySOL(value: string) {
  const padded = value.padStart(10, '0');
  const fraction = padded.slice(-9).replace(/0+$/, '');
  return padded.slice(0, -9) + (fraction ? '.' + fraction : '') + ' SOL';
}

export async function proveWallet(userIdx: string, id: string, wallet: string, signal: AbortSignal): Promise<SolSurplusAccess> {
  if (!validIdx(userIdx) || !bytes(wallet, 32)) throw new TypeError('Invalid wallet proof');
  const readUntil = seconds() + 300;
  const message = [
    'DexWallet SOL surplus inquiry v1', 'Network: solana-devnet', 'Account: ' + userIdx, 'Wallet: ' + wallet,
    'Read refunds and request quotes only. No payment or fee authorization.', 'Valid until (Unix): ' + readUntil,
  ].join('\n');
  const readSignature = await signLocalSolMessage(userIdx, id, wallet, new TextEncoder().encode(message), signal);
  return { wallet, readUntil, readSignature };
}

function checkItem(item: SolSurplusItem, wallet: string) {
  const completed = item.state === 'returned' || item.state === 'residual';
  if (!validIdx(item.eventIdx) || item.wallet !== wallet || !bytes(wallet, 32) || !bytes(item.collector, 32) ||
    !bytes(item.incoming, 64) || !Number.isSafeInteger(item.instruction) || item.instruction < 0 ||
    !states.includes(item.state) || !atoms(item.excessLamports) || !atoms(item.pendingLamports) || !atoms(item.chargedLamports) ||
    (item.outgoing !== undefined && !bytes(item.outgoing, 64)) || (item.lastFeeLamports !== undefined && !atoms(item.lastFeeLamports)) ||
    (item.state !== 'review' && item.responsibility !== 'payer' && item.responsibility !== 'platform') ||
    (completed ? !atoms(item.sentLamports) || item.sentLamports === '0' || !item.outgoing : item.sentLamports !== undefined) ||
    (item.state === 'returned') !== (item.pendingLamports === '0') ||
    BigInt(item.excessLamports) !== BigInt(item.pendingLamports) + BigInt(item.chargedLamports) + BigInt(item.sentLamports ?? 0)) {
    throw new TypeError('Inconsistent SOL refund');
  }
}

export function listRefunds(access: SolSurplusAccess, page: number, signal: AbortSignal) {
  return userRequest(endpoint + 'list', value => {
    const result = decodeData<SolSurplusListData>(value);
    if (!Array.isArray(result.items) || typeof result.hasMore !== 'boolean') throw new TypeError('Invalid SOL refund list');
    for (const item of result.items) {
      checkItem(item, access.wallet);
      if (item.state === 'authorized') checkAmounts(item);
    }
    return result;
  }, { method: 'POST', body: { access, page }, signal });
}

function checkAmounts(q: SolSurplusItem) {
  if (!q.sponsor || !bytes(q.sponsor, 32) || q.sponsor === q.wallet || !atoms(q.netLamports) || !atoms(q.feeLamports) ||
    !atoms(q.totalCapLamports) || q.netLamports === '0' || q.feeLamports === '0' || !Number.isSafeInteger(q.validUntil)) {
    throw new TypeError('Invalid SOL refund terms');
  }
  const charge = q.responsibility === 'payer' ? BigInt(q.feeLamports) : 0n;
  if (BigInt(q.netLamports) + charge !== BigInt(q.pendingLamports) || BigInt(q.chargedLamports) + charge !== BigInt(q.totalCapLamports)) {
    throw new TypeError('Incorrect SOL refund fee or net');
  }
}

// Rebuild the statement from the amounts shown on this device. Never sign RPC-provided bytes.
export function refundMessage(q: SolSurplusItem, original: SolSurplusItem, wallet: string) {
  if (q.state !== 'ready' || !q.quoteIdx || !/^[0-9a-f]{32}$/.test(q.quoteIdx)) throw new TypeError('Invalid SOL quote');
  return statement(q, original, wallet);
}

function statement(q: SolSurplusItem, original: SolSurplusItem, wallet: string) {
  checkItem(q, wallet);
  checkAmounts(q);
  if (original.state !== 'ready' || original.wallet !== wallet || q.validUntil! <= seconds() || q.validUntil! > seconds() + 630 ||
    q.eventIdx !== original.eventIdx || q.incoming !== original.incoming || q.instruction !== original.instruction ||
    q.collector !== original.collector || q.outgoing !== original.outgoing || q.responsibility !== original.responsibility ||
    q.excessLamports !== original.excessLamports || q.chargedLamports !== original.chargedLamports) {
    throw new TypeError('Stale SOL refund quote');
  }
  return [
    'DexWallet SOL surplus refund v1', 'Network: solana-devnet', 'Incoming: ' + q.incoming + '/' + q.instruction,
    'Collector: ' + q.collector, 'Refund wallet: ' + q.wallet, 'Sponsor: ' + q.sponsor,
    'Previous refund: ' + (q.outgoing ?? ''), 'Responsibility: ' + q.responsibility, 'All amounts in lamports',
    'Original excess: ' + q.excessLamports, 'Pending: ' + q.pendingLamports, 'Already charged: ' + q.chargedLamports,
    'Network fee: ' + q.feeLamports, 'Cumulative payer cap including failed attempts: ' + q.totalCapLamports,
    'Net refund: ' + q.netLamports, 'Valid until (Unix): ' + q.validUntil,
  ].join('\n');
}

export function quoteRefund(access: SolSurplusAccess, original: SolSurplusItem, signal: AbortSignal) {
  return userRequest(endpoint + 'quote', value => {
    const quote = decodeData<SolSurplusItem>(value);
    refundMessage(quote, original, access.wallet);
    return quote;
  }, { method: 'POST', body: { access, eventIdx: original.eventIdx }, signal });
}

export async function approveRefund(userIdx: string, id: string, wallet: string, original: SolSurplusItem, quote: SolSurplusItem, signal: AbortSignal) {
  const message = refundMessage(quote, original, wallet);
  const walletSignature = await signLocalSolMessage(userIdx, id, wallet, new TextEncoder().encode(message), signal);
  signal.throwIfAborted();
  if (quote.validUntil! <= seconds()) throw new TypeError('Expired SOL refund');
  const body = { eventIdx: quote.eventIdx, quoteIdx: quote.quoteIdx, walletSignature };
  return userRequest(endpoint + 'authorize', value => {
    const item = decodeData<SolSurplusItem>(value);
    if (item.state !== 'authorized' || statement(item, original, wallet) !== message) {
      throw new TypeError('Unexpected SOL refund authorization');
    }
    return item;
  }, { method: 'POST', body, signal });
}
