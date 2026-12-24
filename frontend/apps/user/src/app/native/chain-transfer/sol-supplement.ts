import { decodeData } from '@dexwallet/api-client';
import type { SolSupplementConfirmRequest, SolSupplementItem, SolSupplementListData, SolSupplementListRequest, SolSupplementPayment } from '@dexwallet/api-contract/platform';
import { base58 } from '@scure/base';
import { depositTokenMint, solanaDepositSOL, solanaDepositUSDC } from '../../../api/solana-assets';
import { userRequest } from '../../../api/account';
import { signLocalSolMessage } from './sign-local-sol';

const endpoint = '/v1/user/sol-supplements/';
const validUntil = () => Math.floor(Date.now() / 1000) + 300;
const idx = (value: string) => typeof value === 'string' && /^0\d{16,19}$/.test(value);
const bytes = (value: string, size: number) => typeof value === 'string' && value.length <= 88 && base58.decode(value).length === size;
const amount = (value: string) => typeof value === 'string' && /^[1-9]\d{0,19}$/.test(value) && BigInt(value) <= 0xffffffffffffffffn;

function mintOf(asset: string) {
  if (asset === solanaDepositSOL) return '';
  const mint = depositTokenMint(asset);
  if (!mint) throw new TypeError('Invalid Solana supplement asset');
  return base58.encode(mint);
}

function statementHeader(asset: string, action: 'supplement' | 'supplement inquiry') {
  const mint = mintOf(asset);
  const symbol = asset === solanaDepositSOL ? 'SOL' : asset === solanaDepositUSDC ? 'USDC' : 'Test USDT';
  return [
    'DexWallet ' + symbol + ' ' + action + ' v1', 'Network: solana-devnet',
    ...(mint ? ['Mint: ' + mint, 'Decimals: 6'] : []),
  ];
}

function payment(part: SolSupplementPayment) {
  if (!idx(part.eventIdx) || !bytes(part.signature, 64) || !Number.isSafeInteger(part.instruction) || part.instruction < 0 || !amount(part.atoms)) {
    throw new TypeError('Invalid Solana receipt');
  }
  return [part.eventIdx, part.signature, part.instruction, part.atoms].join(' ');
}

// Build the signed terms from the displayed fields. Never sign a server-provided message.
function terms(item: SolSupplementItem, wallet: string, asset: string) {
  const first = payment(item.first);
  const second = payment(item.second);
  if (item.assetId !== asset || (item.mint ?? '') !== mintOf(asset) ||
    item.wallet !== wallet || !bytes(wallet, 32) || !bytes(item.collector, 32) || item.collector === wallet ||
    !idx(item.merchantIdx) || !idx(item.requestIdx) || typeof item.proposalIdx !== 'string' || !/^[a-f0-9]{32}$/.test(item.proposalIdx) ||
    item.first.eventIdx === item.second.eventIdx || item.first.signature === item.second.signature ||
    typeof item.confirmed !== 'boolean' || !amount(item.totalAtoms) ||
    BigInt(item.totalAtoms) !== BigInt(item.first.atoms) + BigInt(item.second.atoms)) {
    throw new TypeError('Inconsistent Solana receipts');
  }
  return [
    'Collector: ' + item.collector, 'Merchant: ' + item.merchantIdx,
    'Request: ' + item.requestIdx, 'Proposal: ' + item.proposalIdx,
    'First: ' + first, 'Second: ' + second, (asset === solanaDepositSOL ? 'Total lamports: ' : 'Total atoms: ') + item.totalAtoms,
  ].join('\n');
}

export async function listSupplements(userIdx: string, id: string, wallet: string, assetId: string, page: number, signal: AbortSignal) {
  if (!idx(userIdx) || !bytes(wallet, 32)) throw new TypeError('Invalid wallet proof');
  const readUntil = validUntil();
  const message = [
    ...statementHeader(assetId, 'supplement inquiry'), 'Account: ' + userIdx, 'Wallet: ' + wallet,
    'Read paired receipts only. No allocation, payment or fee authorization.', 'Valid until (Unix): ' + readUntil,
  ].join('\n');
  const readSignature = await signLocalSolMessage(userIdx, id, wallet, new TextEncoder().encode(message), signal);
  signal.throwIfAborted();
  const body: SolSupplementListRequest = { wallet, assetId, page, readUntil, readSignature };
  return userRequest(endpoint + 'list', value => {
    const result = decodeData<SolSupplementListData>(value);
    if (!Array.isArray(result.items) || typeof result.hasMore !== 'boolean') throw new TypeError('Invalid Solana supplement list');
    for (const item of result.items) terms(item, wallet, assetId);
    return result;
  }, { method: 'POST', body, signal });
}

export async function confirmSupplement(userIdx: string, id: string, wallet: string, assetId: string, item: SolSupplementItem, signal: AbortSignal) {
  if (!idx(userIdx) || item.confirmed) throw new TypeError('Invalid Solana supplement');
  const signedUntil = validUntil();
  const details = terms(item, wallet, assetId);
  const message = [
    ...statementHeader(assetId, 'supplement'), 'Account: ' + userIdx, 'Wallet: ' + wallet, details,
    'Apply these two receipts only. No new transfer or fee.', 'Valid until (Unix): ' + signedUntil,
  ].join('\n');
  const walletSignature = await signLocalSolMessage(userIdx, id, wallet, new TextEncoder().encode(message), signal);
  signal.throwIfAborted();
  const body: SolSupplementConfirmRequest = { requestIdx: item.requestIdx, proposalIdx: item.proposalIdx, signedUntil, walletSignature };
  return userRequest(endpoint + 'confirm', value => {
    const accepted = decodeData<SolSupplementItem>(value);
    if (!accepted.confirmed || terms(accepted, wallet, assetId) !== details) throw new TypeError('Unexpected Solana confirmation');
    return accepted;
  }, { method: 'POST', body, signal });
}
