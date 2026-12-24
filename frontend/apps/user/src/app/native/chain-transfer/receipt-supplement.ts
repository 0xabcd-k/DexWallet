import { decodeData } from '@dexwallet/api-client';
import type { BaseSupplementConfirmRequest, BaseSupplementItem, BaseSupplementListData, BaseSupplementListRequest, BaseSupplementPayment, SolSupplementConfirmRequest, SolSupplementItem, SolSupplementListData, SolSupplementListRequest, SolSupplementPayment } from '@dexwallet/api-contract/platform';
import { base58 } from '@scure/base';
import { depositTokenMint, solanaDepositSOL, solanaDepositUSDC } from '../../../api/solana-assets';
import { userRequest } from '../../../api/account';
import { signLocalSolMessage } from './sign-local-sol';
import { baseDepositETH, baseDepositUSDC, baseUSDCContract } from './base-deposit-asset';
import { signBaseDigest } from './base-deposit';
import { baseSurplusDigest } from './base-surplus';

export type SupplementItem = SolSupplementItem | BaseSupplementItem;
type Payment = SolSupplementPayment | BaseSupplementPayment;
const isBase = (asset: string) => asset === baseDepositETH || asset === baseDepositUSDC;
const endpoint = (asset: string) => isBase(asset) ? '/v1/user/base-supplements/' : '/v1/user/sol-supplements/';
const address = (s: string) => typeof s === 'string' && /^0x[0-9a-f]{40}$/.test(s) && BigInt(s) !== 0n;
const validUntil = () => Math.floor(Date.now() / 1000) + 300;
const idx = (value: string) => typeof value === 'string' && /^0\d{16,19}$/.test(value);
const bytes = (value: string, size: number) => typeof value === 'string' && value.length <= 88 && base58.decode(value).length === size;
const amount = (value: string, asset: string) => isBase(asset)
  ? typeof value === 'string' && /^[1-9]\d{0,77}$/.test(value) && BigInt(value) < 1n << 256n
  : typeof value === 'string' && /^[1-9]\d{0,19}$/.test(value) && BigInt(value) <= 0xffffffffffffffffn;

function mintOf(asset: string) {
  if (asset === solanaDepositSOL) return '';
  const mint = depositTokenMint(asset);
  if (!mint) throw new TypeError('Invalid Solana supplement asset');
  return base58.encode(mint);
}

function statementHeader(asset: string, action: 'supplement' | 'supplement inquiry') {
  if (isBase(asset)) {
    const token = asset === baseDepositUSDC;
    return [
      'DexWallet ' + (token ? 'USDC' : 'ETH') + ' ' + action + ' v1', 'Network: base-sepolia (84532)',
      ...(token ? ['Contract: ' + baseUSDCContract.toLowerCase(), 'Decimals: 6'] : ['Decimals: 18']),
    ];
  }
  const mint = mintOf(asset);
  const symbol = asset === solanaDepositSOL ? 'SOL' : asset === solanaDepositUSDC ? 'USDC' : 'Test USDT';
  return [
    'DexWallet ' + symbol + ' ' + action + ' v1', 'Network: solana-devnet',
    ...(mint ? ['Mint: ' + mint, 'Decimals: 6'] : []),
  ];
}

function payment(part: Payment, asset: string) {
  if (!idx(part.eventIdx) || !amount(part.atoms, asset)) throw new TypeError('Invalid receipt');
  if ('txHash' in part) {
    if (!isBase(asset) || typeof part.txHash !== 'string' || !/^0x[a-f0-9]{64}$/.test(part.txHash) ||
      !Number.isSafeInteger(part.logIndex) || part.logIndex < 0 || part.logIndex > 0x7fffffff ||
      (asset === baseDepositETH && part.logIndex !== 0)) throw new TypeError('Invalid Base receipt');
    return [part.eventIdx, part.txHash, part.logIndex, part.atoms].join(' ');
  }
  if (isBase(asset) || !bytes(part.signature, 64) || !Number.isSafeInteger(part.instruction) || part.instruction < 0) {
    throw new TypeError('Invalid Solana receipt');
  }
  return [part.eventIdx, part.signature, part.instruction, part.atoms].join(' ');
}

export function basePair(item: SupplementItem): item is BaseSupplementItem {
  return isBase(item.assetId);
}

function validWallet(wallet: string, asset: string) {
  return isBase(asset) ? address(wallet) : bytes(wallet, 32);
}

// Build the signed terms from the displayed fields. Never sign a server-provided message.
function terms(item: SupplementItem, wallet: string, asset: string) {
  const first = payment(item.first, asset);
  const second = payment(item.second, asset);
  if (item.assetId !== asset || item.wallet !== wallet || !validWallet(wallet, asset) ||
    !validWallet(item.collector, asset) || item.collector === wallet ||
    !idx(item.merchantIdx) || !idx(item.requestIdx) || typeof item.proposalIdx !== 'string' || !/^[a-f0-9]{32}$/.test(item.proposalIdx) ||
    item.first.eventIdx === item.second.eventIdx || typeof item.confirmed !== 'boolean' || !amount(item.totalAtoms, asset) ||
    BigInt(item.totalAtoms) !== BigInt(item.first.atoms) + BigInt(item.second.atoms)) {
    throw new TypeError('Inconsistent receipts');
  }
  if (basePair(item)) {
    const contract = asset === baseDepositUSDC ? baseUSDCContract.toLowerCase() : '';
    if ((item.contract ?? '') !== contract || item.first.txHash === item.second.txHash) throw new TypeError('Inconsistent Base receipts');
  } else if ((item.mint ?? '') !== mintOf(asset) || item.first.signature === item.second.signature) {
    throw new TypeError('Inconsistent Solana receipts');
  }
  return [
    'Collector: ' + item.collector, 'Merchant: ' + item.merchantIdx,
    'Request: ' + item.requestIdx, 'Proposal: ' + item.proposalIdx,
    'First: ' + first, 'Second: ' + second, (asset === solanaDepositSOL ? 'Total lamports: ' : 'Total atoms: ') + item.totalAtoms,
  ].join('\n');
}

async function signProof(userIdx: string, id: string, wallet: string, asset: string, message: string, until: number, signal: AbortSignal) {
  const check = () => {
    signal.throwIfAborted();
    if (until <= Math.floor(Date.now() / 1000)) throw new TypeError('Expired receipt statement');
  };
  check();
  const signature = isBase(asset)
    ? await signBaseDigest(userIdx, id, wallet, baseSurplusDigest(message), signal, check)
    : await signLocalSolMessage(userIdx, id, wallet, new TextEncoder().encode(message), signal);
  check();
  return signature;
}

export async function listSupplements(userIdx: string, id: string, wallet: string, assetId: string, page: number, signal: AbortSignal) {
  if (!idx(userIdx) || !validWallet(wallet, assetId)) throw new TypeError('Invalid wallet proof');
  const readUntil = validUntil();
  const message = [
    ...statementHeader(assetId, 'supplement inquiry'), 'Account: ' + userIdx, 'Wallet: ' + wallet,
    'Read paired receipts only. No allocation, payment or fee authorization.', 'Valid until (Unix): ' + readUntil,
  ].join('\n');
  const readSignature = await signProof(userIdx, id, wallet, assetId, message, readUntil, signal);
  const body: SolSupplementListRequest | BaseSupplementListRequest = { wallet, assetId, page, readUntil, readSignature };
  return userRequest(endpoint(assetId) + 'list', value => {
    const result = decodeData<SolSupplementListData | BaseSupplementListData>(value);
    if (!Array.isArray(result.items) || typeof result.hasMore !== 'boolean') throw new TypeError('Invalid supplement list');
    for (const item of result.items) terms(item, wallet, assetId);
    return result;
  }, { method: 'POST', body, signal });
}

export async function confirmSupplement(userIdx: string, id: string, wallet: string, assetId: string, item: SupplementItem, signal: AbortSignal) {
  if (!idx(userIdx) || item.confirmed) throw new TypeError('Invalid supplement');
  const signedUntil = validUntil();
  const details = terms(item, wallet, assetId);
  const message = [
    ...statementHeader(assetId, 'supplement'), 'Account: ' + userIdx, 'Wallet: ' + wallet, details,
    'Apply these two receipts only. No new transfer or fee.', 'Valid until (Unix): ' + signedUntil,
  ].join('\n');
  const walletSignature = await signProof(userIdx, id, wallet, assetId, message, signedUntil, signal);
  const body: SolSupplementConfirmRequest | BaseSupplementConfirmRequest = { requestIdx: item.requestIdx, proposalIdx: item.proposalIdx, signedUntil, walletSignature };
  return userRequest(endpoint(assetId) + 'confirm', value => {
    const accepted = decodeData<SupplementItem>(value);
    if (!accepted.confirmed || terms(accepted, wallet, assetId) !== details) throw new TypeError('Unexpected receipt confirmation');
    return accepted;
  }, { method: 'POST', body, signal });
}
