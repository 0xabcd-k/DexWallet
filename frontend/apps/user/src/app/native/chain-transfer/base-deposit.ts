import { decodeData } from '@dexwallet/api-client';
import type { DepositQuoteData, BaseDepositOrderData, MerchantBaseUsdcQuoteData, MerchantBaseEthQuoteData, MerchantCombinedBaseEthPreviewData, MerchantCombinedBaseUsdcPreviewData, MerchantCheckoutData } from '@dexwallet/api-contract/platform';
import { secp256k1 } from '@noble/curves/secp256k1.js';
import { keccak_256 } from '@noble/hashes/sha3.js';
import { bytesToHex, concatBytes, hexToBytes } from '@noble/hashes/utils.js';
import { HDKey } from '@scure/bip32';
import { userRequest } from '../../../api/account';
import { DERIVATION, WalletError } from '../local-wallet/crypto';
import { signWithSeed } from './sign-with-seed';
import { atomicAmount } from './api';

import { validBaseDepositReserve, baseDepositETH as ethAsset, baseDepositUSDC, baseUSDCContract } from './base-deposit-asset';
const idFormat = /^[0-9a-f]{32}$/;
const orders = '/v1/user/base-deposit-orders/';
const hashText = (s: string) => keccak_256(new TextEncoder().encode(s));
const word = (hex: string) => hexToBytes(hex.padStart(64, '0'));
const domainType = hashText('EIP712Domain(string name,string version,uint256 chainId,address verifyingContract)');
function domain(name: string, version: string, verifyingContract: string) {
  return keccak_256(concatBytes(domainType, hashText(name), hashText(version), word((84532).toString(16)), word(verifyingContract.slice(2))));
}
const usdcDomain = domain('USDC', '2', baseUSDCContract);
const ethDomain = domain('DelegationManager', '1', '0xdb9B1e94B5b69Df7e401DDbedE43491141047dB3');
const caveatType = 'Caveat(address enforcer,bytes terms)';
const grantType = hashText('Delegation(address delegate,address delegator,bytes32 authority,Caveat[] caveats,uint256 salt)' + caveatType);
const enforcers = {
  periodAllowance: '9BC0FAf4Aca5AE429F4c06aEEaC517520CB16BD9',
  exactExecution: '146713078D39eCC1F5338309c28405ccf85Abfbb',
  exactCalldata: '99F2e9bF15ce5eC84685604836F71aB835DBBdED',
  timestamp: '1046bb45C8d673d4ea75321280DB34899413c069',
  allowedRedeemer: 'E144b0b2618071B4E56f746313528a669c7E65c5',
  allowedTarget: '7F20f61b1f09b08D970938F6fa563634d65c4EeB',
  revocationNonce: 'DE4f2FAC4B3D87A1d9953Ca5FC09FCa7F366254f',
} as const;
function ethGrant(owner: string, payer: string, amount: bigint, start: number, expiry: number, salt: Uint8Array, exactPayment = false) {
  const unlimited = word('ff'.repeat(32));
  const addressBytes = hexToBytes(payer.slice(2));
  const caveat = (enforcer: string, terms: Uint8Array) =>
    keccak_256(concatBytes(hashText(caveatType), word(enforcer), keccak_256(terms)));
  const caveats = keccak_256(concatBytes(
    caveat(enforcers.periodAllowance, concatBytes(word(amount.toString(16)), unlimited, word(start.toString(16)))),
    exactPayment ? caveat(enforcers.exactExecution, concatBytes(addressBytes, word(amount.toString(16))))
      : caveat(enforcers.exactCalldata, new Uint8Array()),
    caveat(enforcers.timestamp, word(expiry.toString(16))),
    caveat(enforcers.allowedRedeemer, addressBytes),
    caveat(enforcers.allowedTarget, addressBytes),
    caveat(enforcers.revocationNonce, word('0')),
  ));
  return keccak_256(concatBytes(grantType, word(payer.slice(2)), word(owner.slice(2)), unlimited, caveats, salt));
}
const transferType = hashText('TransferWithAuthorization(address from,address to,uint256 value,uint256 validAfter,uint256 validBefore,bytes32 nonce)');
const nonceDomain = 'dexwallet:deposit:base-sepolia:';
const address = (v: unknown): v is string => typeof v === 'string' && /^0x[0-9a-fA-F]{40}$/.test(v) && !/^0x0{40}$/.test(v);
export const lastBaseQuoteKey = (userIdx: string, forOther = false) =>
  (forOther ? 'dexwallet:base-deposit:last-beneficiary:' : 'dexwallet:base-deposit:last:') + userIdx;

export function baseDepositDigest(q: DepositQuoteData) {
  const isETH = q.assetId === ethAsset;
  if ((!isETH && q.assetId !== baseDepositUSDC) || q.gasAssetId !== ethAsset || !q.walletFeePreview ||
    !q.quoteIdx || !idFormat.test(q.quoteIdx) || !address(q.walletAddress) || !address(q.baseRecipient) || !address(q.baseFeePayer) ||
    [q.baseRecipient,q.baseFeePayer].some(addr => addr.toLowerCase() === q.walletAddress!.toLowerCase()) ||
    !Number.isSafeInteger(q.baseValidBefore) || q.baseValidBefore! <= Math.floor(q.expiresAt / 1000) ||
    !q.maxGas || q.maxGas !== q.estimatedGas || (atomicAmount(q.maxGas, 18) ?? 0n) <= 0n) throw new TypeError('Invalid Base signing terms');
  const atoms = atomicAmount(q.payQuantity, isETH ? 18 : 6);
  if (!atoms || atoms >= 1n << 256n) throw new TypeError('Invalid Base deposit quantity');
  if (q.beneficiaryIdx !== undefined && !/^0\d{16,19}$/.test(q.beneficiaryIdx)) throw new TypeError('Invalid Base beneficiary');
  const tag = hashText(q.beneficiaryIdx ? nonceDomain + 'beneficiary:' + q.quoteIdx + ':' + q.beneficiaryIdx : nonceDomain);
  const salt = concatBytes(tag.slice(0, 16), hexToBytes(q.quoteIdx));
  if (isETH && (q.baseRecipient.toLowerCase() !== q.baseFeePayer.toLowerCase() || !Number.isSafeInteger(q.quotedAt) || q.quotedAt <= 0 || q.quotedAt >= q.expiresAt)) throw new TypeError('Invalid native ETH permission');
  const message = isETH ? ethGrant(q.walletAddress, q.baseFeePayer, atoms, Math.floor(q.quotedAt / 1000), q.baseValidBefore!, salt)
    : keccak_256(concatBytes(transferType, word(q.walletAddress.slice(2)), word(q.baseRecipient.slice(2)),
    word(atoms.toString(16)), word('0'), word(q.baseValidBefore!.toString(16)), salt));
  return keccak_256(concatBytes(Uint8Array.of(25, 1), isETH ? ethDomain : usdcDomain, message));
}

function validFeeReceipt(o: BaseDepositOrderData) {
  const { baseFailureFeeCapUsd: cap, baseFailureFeeChargedUsd: charged, baseFailureFeeOutcome: outcome } = o;
  const cents = (value: unknown) => typeof value === 'string' && /^(0|[1-9]\d*)\.\d{2}$/.test(value) ? atomicAmount(value, 2) : undefined;
  if (cap === undefined) return charged === undefined && outcome === undefined;
  const limit = cents(cap);
  if (limit === undefined) return false;
  if (outcome === undefined) return charged === undefined && o.state !== 'credited';
  const actual = cents(charged);
  if (actual === undefined || actual > limit || (outcome !== 'ordinary_failure' && actual !== 0n)) return false;
  if (outcome === 'covered_on_chain') return o.state === 'credited' || o.state === 'review';
  return o.state === 'failed' && ['below_cent', 'ordinary_failure', 'platform_fault', 'not_executed'].includes(outcome);
}

function orderData(value: unknown, idx: string) {
  const o = decodeData<BaseDepositOrderData>(value);
  // Servers before business 44 returned only USDC orders.
  const assetId = o.assetId === undefined ? baseDepositUSDC : o.assetId;
  if (!validFeeReceipt(o) || (o.beneficiaryIdx !== undefined && (o.assetId === undefined || !/^0\d{16,19}$/.test(o.beneficiaryIdx))) || ![ethAsset, baseDepositUSDC].includes(assetId) || o.quoteIdx !== idx || !['awaiting_signature','expired','accepted','signed','review','credited','failed'].includes(o.state) ||
    (o.txHash !== undefined && !/^0x[a-f0-9]{64}$/.test(o.txHash)) ||
    (o.state === 'failed' && (o.actualFeeWei === undefined || (!o.txHash && !(o.baseFailureFeeOutcome === 'not_executed' && o.actualFeeWei === '0')))) ||
    (['signed','credited'].includes(o.state) && !o.txHash) ||
    (['awaiting_signature','expired','accepted'].includes(o.state) && o.txHash !== undefined) ||
    (o.actualFeeWei !== undefined && !/^(0|[1-9]\d{0,77})$/.test(o.actualFeeWei)) ||
    (o.state === 'credited' ? !o.actualFeeWei || !o.creditedUsd || !/^\d+\.\d{2}$/.test(o.creditedUsd) || o.creditedUsd === '0.00' : o.creditedUsd !== undefined)) {
    throw new TypeError('Invalid Base deposit order status');
  }
  return { ...o, assetId };
}
export function getBaseOrder(idx: string, signal: AbortSignal) {
  if (!idFormat.test(idx)) throw new TypeError('Invalid Base order ID');
  return userRequest(orders + idx, v => orderData(v, idx), { signal });
}
export async function authorizeBaseDeposit(userIdx: string, walletId: string, q: DepositQuoteData, deadline: number, signal: AbortSignal, onSubmit?: () => void) {
  const digest = baseDepositDigest(q), idx = q.quoteIdx!;
  const original = await getBaseOrder(idx, signal);
  if (original.baseFailureFeeCapUsd !== q.baseFailureFeeCapUsd || original.assetId !== q.assetId || original.beneficiaryIdx !== q.beneficiaryIdx) throw new TypeError('Deposit order differs from quote');
  if (original.state !== 'awaiting_signature') return original;
  if (!validBaseDepositReserve(q)) throw new TypeError('Invalid Base deposit fee authorization');
  const check = () => { signal.throwIfAborted(); if (Date.now() >= deadline) throw new Error('Quote expired'); };
  check();
  const signature = await signBaseDigest(userIdx, walletId, q.walletAddress!, digest, signal, check);
  check();
  onSubmit?.();
  const accepted = await userRequest(orders + 'authorize', v => orderData(v, idx), { method: 'POST', body: { quoteIdx: idx, userSignature: signature, baseFailureFeeCapUsd: q.baseFailureFeeCapUsd }, signal });
  if (accepted.baseFailureFeeCapUsd !== q.baseFailureFeeCapUsd || accepted.assetId !== q.assetId || accepted.beneficiaryIdx !== q.beneficiaryIdx || ['awaiting_signature','expired'].includes(accepted.state)) throw new TypeError('Missing Base deposit authorization');
  return accepted;
}

export function signBaseDigest(userIdx: string, walletId: string, wallet: string, digest: Uint8Array, signal: AbortSignal, check: () => void) {
  return signWithSeed(userIdx, walletId, signal, seed => {
    const root = HDKey.fromMasterSeed(seed), key = root.derive(DERIVATION.base);
    try {
      check();
      if (!key.privateKey) throw new WalletError('LOCAL_DERIVATION_FAILED');
      const pub = secp256k1.getPublicKey(key.privateKey, false);
      if ('0x' + bytesToHex(keccak_256(pub.slice(1)).slice(-20)) !== wallet.toLowerCase()) throw new WalletError('LOCAL_VIEW_CLOSED');
      const sig = secp256k1.sign(digest, key.privateKey, { prehash: false, format: 'recovered' });
      return '0x' + bytesToHex(concatBytes(sig.slice(1), Uint8Array.of(sig[0]! + 27)));
    } finally { root.wipePrivateData(); key.wipePrivateData(); }
  });
}

const receiveType = hashText('ReceiveWithAuthorization(address from,address to,uint256 value,uint256 validAfter,uint256 validBefore,bytes32 nonce)');
export type MerchantBaseQuote = MerchantBaseUsdcQuoteData | MerchantBaseEthQuoteData;
export type CombinedBaseQuote = MerchantCombinedBaseEthPreviewData | MerchantCombinedBaseUsdcPreviewData;
export function checkMerchantBaseGas(q: MerchantBaseQuote | CombinedBaseQuote) {
  const units = (v: unknown, n: number) => typeof v === 'string' ? atomicAmount(v, n) : undefined;
  const rate = units(q.usdPerEth, 18), main = units(q.feeCapEth, 18);
  const estimate = units(q.changeGasEstimateEth, 18), cap = units(q.changeGasBudgetEth, 18);
  if (!rate || !main || !estimate || !cap || estimate > cap ||
    units(q.changeGasEstimateUsd,36) !== estimate * rate || units(q.changeGasBudgetUsd,36) !== cap * rate ||
    units(q.basePaymentCapUsd,2) !== main * rate / (10n ** 34n) ||
    units(q.baseChangeCapUsd,2) !== cap * rate / (10n ** 34n)) throw new TypeError('Inconsistent Base gas authorization');
}
const ceil = (n: bigint, d: bigint) => (n + d - 1n) / d;

// Round the USDC principal and the ETH fee independently to whole token atoms.
function checkedUsdcTotal(q: MerchantBaseUsdcQuoteData | MerchantCombinedBaseUsdcPreviewData, cents: bigint, eth: bigint, wei: bigint) {
  const usdc = atomicAmount(q.usdPerUsdc, 18), fee = atomicAmount(q.feeCapUsdc, 6);
  const principal = atomicAmount(q.principalUsdc, 6), total = atomicAmount(q.totalUsdc, 6);
  if (!usdc || !fee || !principal || !total || total >= 1n << 256n || total !== principal + fee ||
      principal !== ceil(cents * 10n ** 22n, usdc) || fee !== ceil(wei * eth, usdc * 10n ** 12n)) {
    throw new TypeError('Base merchant amount differs from locked rates');
  }
  return total;
}

export function checkCombinedBase(q: CombinedBaseQuote, order: MerchantCheckoutData, balanceCents: bigint, wallet: string, asset: 'ETH' | 'USDC') {
  checkMerchantBaseGas(q);
  const chain = atomicAmount(q.chainUsd, 2), eth = atomicAmount(q.usdPerEth, 18);
  const main = atomicAmount(q.basePaymentCapUsd, 2), change = atomicAmount(q.baseChangeCapUsd, 2);
  const fee = atomicAmount(q.feeCapEth, 18);
  if (q.orderIdx !== order.idx || q.amountUsd !== order.amountUsd || !address(q.walletAddress) ||
      q.walletAddress.toLowerCase() !== wallet.toLowerCase() || !Number.isSafeInteger(q.expiresAt) ||
      q.expiresAt <= Date.now() || q.expiresAt > order.expiresAt || !eth || !fee ||
      typeof q.insufficientUsd !== 'boolean' || atomicAmount(q.balanceUsd, 2) !== balanceCents ||
      !chain || chain + balanceCents !== atomicAmount(order.amountUsd, 2) ||
      main === undefined || change === undefined || atomicAmount(q.requiredUsd, 2) !== balanceCents + main + change) {
    throw new TypeError('Inconsistent combined Base estimate');
  }
  const short = q.insufficientUsd || ('totalUsdc' in q ? q.insufficientUsdc : q.insufficientEth);
  if ('digest' in q || (short ? q.quoteIdx !== undefined : typeof q.quoteIdx !== 'string' || !idFormat.test(q.quoteIdx))) {
    throw new TypeError('Unexpected combined Base offer');
  }
  if ('totalUsdc' in q) {
    if (asset !== 'USDC' || typeof q.insufficientUsdc !== 'boolean' || 'totalEth' in q) {
      throw new TypeError('Unexpected Base USDC preview');
    }
    checkedUsdcTotal(q, chain, eth, fee);
  } else {
    const principal = atomicAmount(q.principalEth, 18);
    if (asset !== 'ETH' || typeof q.insufficientEth !== 'boolean' || !principal || principal !== ceil(chain * 10n ** 34n, eth) ||
        atomicAmount(q.totalEth, 18) !== principal + fee) throw new TypeError('Inconsistent combined Base ETH estimate');
  }
}

export function baseCollectionDigest(native: boolean, wallet: string, recipient: string, total: bigint, start: number, validBefore: number, salt: Uint8Array) {
  const message = native ? ethGrant(wallet, recipient, total, start, validBefore, salt, true) :
    keccak_256(concatBytes(receiveType, word(wallet.slice(2)), word(recipient.slice(2)), word(total.toString(16)), word('0'), word(validBefore.toString(16)), salt));
  return keccak_256(concatBytes(Uint8Array.of(25, 1), native ? ethDomain : usdcDomain, message));
}

export function merchantBaseDigest(q: MerchantBaseQuote, order: string, usd: string, wallet: string) {
  if (!/^0\d{16,19}$/.test(order) || q.orderIdx !== order || q.amountUsd !== usd || !idFormat.test(q.quoteIdx) ||
      !address(wallet) || !address(q.walletAddress) || !address(q.recipient) || wallet.toLowerCase() !== q.walletAddress.toLowerCase() ||
      wallet.toLowerCase() === q.recipient.toLowerCase() || !Number.isSafeInteger(q.expiresAt) || q.expiresAt <= Date.now() ||
      !Number.isSafeInteger(q.validBefore) || q.validBefore <= Math.floor(q.expiresAt / 1000)) throw new TypeError('Invalid Base merchant authorization');
  if (q.basePaymentCapUsd !== undefined || q.baseChangeCapUsd !== undefined) checkMerchantBaseGas(q);
  const cents = atomicAmount(usd, 2), eth = atomicAmount(q.usdPerEth, 18), wei = atomicAmount(q.feeCapEth, 18);
  if (!cents || !eth || !wei) throw new TypeError('Invalid Base price or budget');
  const native = 'totalEth' in q;
  const salt = hashText('dexwallet:merchant:' + (native ? ethAsset : baseDepositUSDC) + ':' + order + ':' + q.quoteIdx);
  let amount: bigint;
  if (native) {
    const principal = atomicAmount(q.principalEth, 18), total = atomicAmount(q.totalEth, 18);
    if (!principal || !total || total >= 1n << 256n || total !== principal + wei ||
        principal !== ceil(cents * 10n ** 34n, eth) || !Number.isSafeInteger(q.quotedAt) ||
        q.quotedAt <= 0 || q.quotedAt >= q.expiresAt) throw new TypeError('Invalid native ETH merchant grant');
    amount = total;
  } else {
    amount = checkedUsdcTotal(q, cents, eth, wei);
  }
  const digest = baseCollectionDigest(native, wallet, q.recipient, amount, native ? Math.floor(q.quotedAt / 1000) : 0, q.validBefore, salt);
  if ('0x' + bytesToHex(digest) !== q.digest) throw new TypeError('Base merchant signature digest mismatch');
  return digest;
}

export function signMerchantBase(userIdx: string, walletId: string, q: MerchantBaseQuote, order: string, usd: string, wallet: string, signal: AbortSignal) {
  const digest = merchantBaseDigest(q, order, usd, wallet);
  return signBaseDigest(userIdx, walletId, wallet, digest, signal, () => {
    signal.throwIfAborted();
    if (Date.now() >= q.expiresAt) throw new Error('Quote expired');
  });
}
