import { decodeData } from '@dexwallet/api-client';
import type { SolSurplusAccess, SolSurplusItem, SolSurplusListData } from '@dexwallet/api-contract/platform';
import { base58 } from '@scure/base';
import { solanaDepositSOL as sol, solanaDepositUSDC as usdc, depositTokenMint, solanaAssetSymbol } from '../../../api/solana-assets';
import { userRequest } from '../../../api/account';
import { isWholeReceiptRefund } from './refund-kind';
import { signLocalSolMessage } from './sign-local-sol';

const endpoint = '/v1/user/sol-surplus-returns/';
const states = ['review', 'ready', 'authorized', 'paying', 'fee_review', 'returned', 'residual'];
const seconds = () => Math.floor(Date.now() / 1000);
const validIdx = (value: string) => typeof value === 'string' && /^0\d{16,19}$/.test(value);
const bytes = (value: string, length: number) => typeof value === 'string' && value.length <= 88 && base58.decode(value).length === length;
const atoms = (value: unknown): value is string => typeof value === 'string' && /^(0|[1-9]\d{0,19})$/.test(value) && BigInt(value) <= 0xffffffffffffffffn;

function refundMint(asset: string) {
  if (asset === sol) return undefined;
  const mint = depositTokenMint(asset);
  if (!mint) throw new TypeError('Invalid refund asset');
  return base58.encode(mint);
}

function statementLabel(asset: string) {
  return asset === sol ? 'SOL' : asset === usdc ? 'USDC' : 'Test USDT';
}

export function displayQuantity(value: string, asset: string) {
  const places = asset === sol ? 9 : 6;
  const padded = value.padStart(places + 1, '0');
  const fraction = padded.slice(-places).replace(/0+$/, '');
  return padded.slice(0, -places) + (fraction ? '.' + fraction : '') + ' ' + solanaAssetSymbol(asset);
}

export function displaySOL(value: string) {
  return displayQuantity(value, sol);
}

export async function proveWallet(userIdx: string, id: string, wallet: string, assetId: string, signal: AbortSignal): Promise<SolSurplusAccess> {
  if (!validIdx(userIdx) || !bytes(wallet, 32)) throw new TypeError('Invalid wallet proof');
  const readUntil = seconds() + 300;
  const mint = refundMint(assetId);
  const message = [
    'DexWallet ' + statementLabel(assetId) + ' surplus inquiry v1', 'Network: solana-devnet',
    ...(mint ? ['Mint: ' + mint] : []),
    'Account: ' + userIdx, 'Wallet: ' + wallet,
    'Read refunds and request quotes only. No payment or fee authorization.', 'Valid until (Unix): ' + readUntil,
  ].join('\n');
  const readSignature = await signLocalSolMessage(userIdx, id, wallet, new TextEncoder().encode(message), signal);
  return { assetId, wallet, readUntil, readSignature };
}

function checkItem(item: SolSurplusItem, wallet: string) {
  const completed = item.state === 'returned' || item.state === 'residual';
  if ((item.returnKind !== undefined && (item.instruction > (item.assetId === sol ? 0 : 1) ||
    !isWholeReceiptRefund(item.returnKind))) ||
    item.mint !== refundMint(item.assetId) ||
    (item.lastFundingLamports !== undefined && !atoms(item.lastFundingLamports)) ||
    !validIdx(item.eventIdx) || item.wallet !== wallet || !bytes(wallet, 32) || !bytes(item.collector, 32) ||
    !bytes(item.incoming, 64) || !Number.isSafeInteger(item.instruction) || item.instruction < 0 ||
    !states.includes(item.state) || !atoms(item.excessAtoms) || !atoms(item.pendingAtoms) || !atoms(item.chargedAtoms) ||
    (item.outgoing !== undefined && !bytes(item.outgoing, 64)) || (item.lastFeeLamports !== undefined && !atoms(item.lastFeeLamports)) ||
    (item.state !== 'review' && item.responsibility !== 'payer' && item.responsibility !== 'platform') ||
    (completed ? !atoms(item.sentAtoms) || item.sentAtoms === '0' || !item.outgoing : item.sentAtoms !== undefined) ||
    (item.state === 'returned') !== (item.pendingAtoms === '0') ||
    BigInt(item.excessAtoms) !== BigInt(item.pendingAtoms) + BigInt(item.chargedAtoms) + BigInt(item.sentAtoms ?? 0)) {
    throw new TypeError('Inconsistent SOL refund');
  }
}

export function listRefunds(access: SolSurplusAccess, page: number, signal: AbortSignal) {
  return userRequest(endpoint + 'list', value => {
    const result = decodeData<SolSurplusListData>(value);
    if (!Array.isArray(result.items) || typeof result.hasMore !== 'boolean') throw new TypeError('Invalid SOL refund list');
    for (const item of result.items) {
      if (item.assetId !== access.assetId) throw new TypeError('Different refund asset');
      checkItem(item, access.wallet);
      if (item.state === 'authorized') checkAmounts(item);
    }
    return result;
  }, { method: 'POST', body: { access, page }, signal });
}

function rate(value?: string) {
  if (!value || value.length > 64 || value === '0' || !/^(0|[1-9]\d*)(\.\d*[1-9])?$/.test(value)) throw new TypeError('Invalid refund rate');
  return { amount: BigInt(value.replace('.', '')), scale: 10n ** BigInt(value.split('.')[1]?.length ?? 0) };
}

export function needsFundingConsent(q: SolSurplusItem) {
  return q.responsibility === 'payer' && q.assetId !== sol && q.fundingLamports !== '0';
}

function checkAmounts(q: SolSurplusItem) {
  if (!q.sponsor || !bytes(q.sponsor, 32) || q.sponsor === q.wallet || !atoms(q.netAtoms) || !atoms(q.feeLamports) ||
    !atoms(q.totalCapAtoms) || q.netAtoms === '0' || q.feeLamports === '0' || !Number.isSafeInteger(q.validUntil)) {
    throw new TypeError('Invalid SOL refund terms');
  }
  let charge = q.responsibility === 'payer' ? BigInt(q.feeLamports) : 0n;
  let storage = 0n;
  if (q.assetId !== sol) {
    if (q.usdcUsd !== undefined && (q.assetId !== usdc || (q.tokenUsd !== undefined && q.tokenUsd !== q.usdcUsd))) {
      throw new TypeError('Unexpected USDC rate');
    }
    const native = rate(q.solUsd), token = rate(q.tokenUsd ?? q.usdcUsd);
    const convert = (lamports: bigint) => lamports * native.amount * token.scale / (1000n * native.scale * token.amount);
    if (!atoms(q.fundingLamports) || !atoms(q.fundingCapAtoms)) throw new TypeError('Missing ATA terms');
    charge = convert(charge);
    storage = q.responsibility === 'payer' ? convert(BigInt(q.fundingLamports)) : 0n;
    if (storage !== BigInt(q.fundingCapAtoms)) throw new TypeError('Incorrect ATA cap');
  }
  if (BigInt(q.netAtoms) + charge + storage !== BigInt(q.pendingAtoms) || BigInt(q.chargedAtoms) + charge !== BigInt(q.totalCapAtoms)) {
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
    q.returnKind !== original.returnKind || q.assetId !== original.assetId || q.eventIdx !== original.eventIdx || q.incoming !== original.incoming || q.instruction !== original.instruction ||
    q.collector !== original.collector || q.outgoing !== original.outgoing || q.responsibility !== original.responsibility ||
    q.excessAtoms !== original.excessAtoms || q.chargedAtoms !== original.chargedAtoms) {
    throw new TypeError('Stale SOL refund quote');
  }
  const label = statementLabel(q.assetId);
  const kind = q.returnKind ?? 'surplus';
  const amount = q.returnKind ? 'Original receipt' : 'Original excess';
  if (q.assetId !== sol) return [
    'DexWallet ' + label + ' ' + kind + ' refund v1', 'Network: solana-devnet', 'Mint: ' + q.mint,
    'Incoming: ' + q.incoming + '/' + q.instruction, 'Collector: ' + q.collector, 'Refund wallet: ' + q.wallet,
    'Sponsor: ' + q.sponsor, 'Previous refund: ' + (q.outgoing ?? ''), 'Responsibility: ' + q.responsibility,
    'SOL/USD: ' + q.solUsd, label + '/USD: ' + (q.tokenUsd ?? q.usdcUsd), amount + ' (' + label + ' atoms): ' + q.excessAtoms,
    'Pending (' + label + ' atoms): ' + q.pendingAtoms, 'Already charged (' + label + ' atoms): ' + q.chargedAtoms,
    'Network fee (lamports): ' + q.feeLamports, 'Cumulative payer gas cap including failed attempts (' + label + ' atoms): ' + q.totalCapAtoms,
    'ATA funding (lamports): ' + q.fundingLamports, 'Separate payer ATA cap (' + label + ' atoms): ' + q.fundingCapAtoms,
    'Net refund (' + label + ' atoms): ' + q.netAtoms, 'Valid until (Unix): ' + q.validUntil,
  ].join('\n');
  return [
    'DexWallet SOL ' + kind + ' refund v1', 'Network: solana-devnet', 'Incoming: ' + q.incoming + '/' + q.instruction,
    'Collector: ' + q.collector, 'Refund wallet: ' + q.wallet, 'Sponsor: ' + q.sponsor,
    'Previous refund: ' + (q.outgoing ?? ''), 'Responsibility: ' + q.responsibility, 'All amounts in lamports',
    amount + ': ' + q.excessAtoms, 'Pending: ' + q.pendingAtoms, 'Already charged: ' + q.chargedAtoms,
    'Network fee: ' + q.feeLamports, 'Cumulative payer cap including failed attempts: ' + q.totalCapAtoms,
    'Net refund: ' + q.netAtoms, 'Valid until (Unix): ' + q.validUntil,
  ].join('\n');
}

export function quoteRefund(access: SolSurplusAccess, original: SolSurplusItem, signal: AbortSignal) {
  return userRequest(endpoint + 'quote', value => {
    const quote = decodeData<SolSurplusItem>(value);
    refundMessage(quote, original, access.wallet);
    return quote;
  }, { method: 'POST', body: { access, eventIdx: original.eventIdx }, signal });
}

export async function approveRefund(userIdx: string, id: string, wallet: string, original: SolSurplusItem, quote: SolSurplusItem, acceptFunding: boolean, signal: AbortSignal) {
  if (quote.returnKind && quote.executionEnabled !== true) throw new TypeError('Preview only');
  if (needsFundingConsent(quote) !== acceptFunding) throw new TypeError('Missing ATA approval');
  const message = refundMessage(quote, original, wallet);
  const walletSignature = await signLocalSolMessage(userIdx, id, wallet, new TextEncoder().encode(message), signal);
  signal.throwIfAborted();
  if (quote.validUntil! <= seconds()) throw new TypeError('Expired SOL refund');
  const body = { eventIdx: quote.eventIdx, quoteIdx: quote.quoteIdx, walletSignature, ...(acceptFunding && { acceptFunding }) };
  return userRequest(endpoint + 'authorize', value => {
    const item = decodeData<SolSurplusItem>(value);
    if (item.state !== 'authorized' || statement(item, original, wallet) !== message) {
      throw new TypeError('Unexpected SOL refund authorization');
    }
    return item;
  }, { method: 'POST', body, signal });
}
