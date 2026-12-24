import { decodeData } from '@dexwallet/api-client';
import type { SolSupplementConfirmRequest, SolSupplementItem, SolSupplementListData, SolSupplementListRequest, SolSupplementPayment } from '@dexwallet/api-contract/platform';
import { base58 } from '@scure/base';
import { userRequest } from '../../../api/account';
import { signLocalSolMessage } from './sign-local-sol';

const endpoint = '/v1/user/sol-supplements/';
const validUntil = () => Math.floor(Date.now() / 1000) + 300;
const idx = (value: string) => typeof value === 'string' && /^0\d{16,19}$/.test(value);
const bytes = (value: string, size: number) => typeof value === 'string' && value.length <= 88 && base58.decode(value).length === size;
const amount = (value: string) => typeof value === 'string' && /^[1-9]\d{0,19}$/.test(value) && BigInt(value) <= 0xffffffffffffffffn;

function payment(part: SolSupplementPayment) {
  if (!idx(part.eventIdx) || !bytes(part.signature, 64) || !Number.isSafeInteger(part.instruction) || part.instruction < 0 || !amount(part.lamports)) {
    throw new TypeError('Invalid SOL receipt');
  }
  return [part.eventIdx, part.signature, part.instruction, part.lamports].join(' ');
}

// Build the signed terms from the displayed fields. Never sign a server-provided message.
function terms(item: SolSupplementItem, wallet: string) {
  const first = payment(item.first);
  const second = payment(item.second);
  if (item.wallet !== wallet || !bytes(wallet, 32) || !bytes(item.collector, 32) || item.collector === wallet ||
    !idx(item.merchantIdx) || !idx(item.requestIdx) || typeof item.proposalIdx !== 'string' || !/^[a-f0-9]{32}$/.test(item.proposalIdx) ||
    item.first.eventIdx === item.second.eventIdx || item.first.signature === item.second.signature ||
    typeof item.confirmed !== 'boolean' || !amount(item.totalLamports) ||
    BigInt(item.totalLamports) !== BigInt(item.first.lamports) + BigInt(item.second.lamports)) {
    throw new TypeError('Inconsistent SOL receipts');
  }
  return [
    'Collector: ' + item.collector, 'Merchant: ' + item.merchantIdx,
    'Request: ' + item.requestIdx, 'Proposal: ' + item.proposalIdx,
    'First: ' + first, 'Second: ' + second, 'Total lamports: ' + item.totalLamports,
  ].join('\n');
}

export async function listSupplements(userIdx: string, id: string, wallet: string, page: number, signal: AbortSignal) {
  if (!idx(userIdx) || !bytes(wallet, 32)) throw new TypeError('Invalid wallet proof');
  const readUntil = validUntil();
  const message = [
    'DexWallet SOL supplement inquiry v1', 'Network: solana-devnet', 'Account: ' + userIdx, 'Wallet: ' + wallet,
    'Read paired receipts only. No allocation, payment or fee authorization.', 'Valid until (Unix): ' + readUntil,
  ].join('\n');
  const readSignature = await signLocalSolMessage(userIdx, id, wallet, new TextEncoder().encode(message), signal);
  signal.throwIfAborted();
  const body: SolSupplementListRequest = { wallet, page, readUntil, readSignature };
  return userRequest(endpoint + 'list', value => {
    const result = decodeData<SolSupplementListData>(value);
    if (!Array.isArray(result.items) || typeof result.hasMore !== 'boolean') throw new TypeError('Invalid SOL supplement list');
    for (const item of result.items) terms(item, wallet);
    return result;
  }, { method: 'POST', body, signal });
}

export async function confirmSupplement(userIdx: string, id: string, wallet: string, item: SolSupplementItem, signal: AbortSignal) {
  if (!idx(userIdx) || item.confirmed) throw new TypeError('Invalid SOL supplement');
  const signedUntil = validUntil();
  const details = terms(item, wallet);
  const message = [
    'DexWallet SOL supplement v1', 'Network: solana-devnet', 'Account: ' + userIdx, 'Wallet: ' + wallet, details,
    'Apply these two receipts only. No new transfer or fee.', 'Valid until (Unix): ' + signedUntil,
  ].join('\n');
  const walletSignature = await signLocalSolMessage(userIdx, id, wallet, new TextEncoder().encode(message), signal);
  signal.throwIfAborted();
  const body: SolSupplementConfirmRequest = { requestIdx: item.requestIdx, proposalIdx: item.proposalIdx, signedUntil, walletSignature };
  return userRequest(endpoint + 'confirm', value => {
    const accepted = decodeData<SolSupplementItem>(value);
    if (!accepted.confirmed || terms(accepted, wallet) !== details) throw new TypeError('Unexpected SOL confirmation');
    return accepted;
  }, { method: 'POST', body, signal });
}
