import { decodeData } from '@dexwallet/api-client';
import type { DepositQuoteData, MerchantCombinedTonPreviewData, MerchantCombinedTonUsdtPreviewData, MerchantTonPreviewData, MerchantTonUsdtPreviewData, TonDepositOrderData } from '@dexwallet/api-contract/platform';
import { Address, beginCell, Cell, contractAddress, fromNano, internal, SendMode, WalletContractV5R1 } from '@ton/ton';
import { storeOutListExtendedV5R1 } from '@ton/ton/dist/wallets/v5r1/WalletV5R1Actions.js';
import { storeWalletIdV5R1 } from '@ton/ton/dist/wallets/v5r1/WalletV5R1WalletId.js';
import { mnemonicToPrivateKey, keyPairFromSeed, sign } from '@ton/crypto';
import { sha256 } from '@noble/hashes/sha2.js';
import { mnemonicToSeed } from '@scure/bip39';
import { HDKey } from 'micro-key-producer/slip10.js';
import { Buffer } from '../local-wallet/buffer';
import { DERIVATION, WalletError, type WalletMaterial } from '../local-wallet/crypto';
import { userRequest } from '../../../api/account';
import { atomicAmount } from './api';
import { maxTonW5AdvanceNano, nativeTonAsset, testJettonAsset, testJettonMaster, tonJettonTransferNano } from './ton-deposit-asset';
import { signWithMaterial } from './sign-with-seed';

const path = '/v1/user/ton-deposit-orders/';
const idxPattern = /^[a-f0-9]{32}$/;
const hashPattern = /^[a-f0-9]{64}$/;
export const lastTonQuoteKey = (user: string, forOther = false) =>
  (forOther ? 'dexwallet:ton-deposit:last-beneficiary:' : 'dexwallet:ton-deposit:last:') + user;
const beneficiaryID = /^0\d{16,19}$/;
const network = { networkGlobalId: -3, context: { walletVersion: 'v5r1' as const, workchain: 0, subwalletNumber: 0 } };

type SignableTON = Pick<DepositQuoteData, 'assetId' | 'beneficiaryIdx' | 'tonFailureFeeCapUsd' | 'relayAttached' | 'estimatedGas' | 'tonGasUsdPerTon' | 'emulatedMessageHash' | 'gasUsd' | 'payQuantity' | 'quoteIdx' | 'gasAssetId' | 'walletFeePreview' | 'walletAddress' | 'tonRecipient' | 'tonAuthorizationHash' | 'maxGas' | 'tonValidUntil' | 'tonUserSeqno' | 'expiresAt' | 'tonJettonWalletCode'>;
export function tonDepositDigests(q: SignableTON) { return tonDigests(q); }
type MerchantTONQuote = MerchantTonPreviewData | MerchantTonUsdtPreviewData | MerchantCombinedTonPreviewData | MerchantCombinedTonUsdtPreviewData;
export function w5Address(key: string) {
  return WalletContractV5R1.create({ publicKey: Buffer.from(key, 'hex'), walletId: network }).address.toRawString();
}

export function tonPaymentPayload(wallet: string, collector: string, token: boolean, atoms: bigint, deadlineAt: number,
  seqno: number, codeHex?: string, memo?: string, forwardMemo = false) {
  const sender = Address.parse(wallet), recipient = Address.parseRaw(collector);
  if (sender.workChain !== 0 || sender.equals(recipient)) throw new TypeError('Invalid TON deposit addresses');
  let msg;
  if (token) {
    if (!codeHex || !/^(?:[a-f0-9]{2}){1,4096}$/.test(codeHex)) throw new TypeError('Invalid Jetton wallet code');
    const [code, ...others] = Cell.fromBoc(Buffer.from(codeHex, 'hex'));
    if (!code || others.length || code.hash().toString('base64') !== 'j0Utek39dAZraCNlF3JZ7QVzRDW+drX9S9XYryt8PWg=') throw new TypeError('Unsupported test Jetton wallet code');
    const data = beginCell().storeUint(0, 4).storeCoins(0).storeAddress(sender).storeAddress(Address.parseRaw(testJettonMaster)).endCell();
    const to = contractAddress(0, { code, data });
    let query = BigInt(deadlineAt);
    const comment = memo && beginCell().storeUint(0, 32).storeStringTail(memo).endCell();
    if (comment) {
      const deadline = Buffer.alloc(4);
      deadline.writeUInt32BE(deadlineAt);
      query = Buffer.from(sha256(Uint8Array.from(Buffer.concat([comment.hash(), deadline])))).readBigUInt64BE();
    }
    const body = beginCell().storeUint(0x0f8a7ea5, 32).storeUint(query, 64).storeCoins(atoms)
      .storeAddress(recipient).storeAddress(recipient).storeBit(false).storeCoins(1n);
    if (forwardMemo && comment) body.storeBit(true).storeRef(comment);
    else body.storeBit(false);
    msg = internal({ to, value: tonJettonTransferNano, bounce: true, body: body.endCell() });
  } else {
    if (codeHex !== undefined) throw new TypeError('Unexpected Jetton code');
    msg = internal({ to: recipient, value: atoms, bounce: false, body: memo });
  }
  const payload = beginCell().storeUint(WalletContractV5R1.OpCodes.auth_signed_internal, 32)
    .store(storeWalletIdV5R1(network)).storeUint(deadlineAt, 32).storeUint(seqno, 32)
    .store(storeOutListExtendedV5R1([{ type: 'sendMsg', mode: SendMode.PAY_GAS_SEPARATELY | SendMode.IGNORE_ERRORS, outMsg: msg }])).endCell();
  return { payload, sender };
}

function tonDigests(q: SignableTON, merchant?: MerchantTONQuote) {
  const token = q.assetId === testJettonAsset;
  if (q.beneficiaryIdx !== undefined && !beneficiaryID.test(q.beneficiaryIdx)) throw new TypeError('Invalid TON beneficiary');
  const funded = q.tonFailureFeeCapUsd !== undefined;
  const forward = token ? tonJettonTransferNano : 0n;
  const advance = (typeof q.relayAttached === 'string' ? atomicAmount(q.relayAttached, 9) ?? 0n : 0n) - forward;
  const gas = atomicAmount(q.estimatedGas, 9), rate = q.tonGasUsdPerTon && atomicAmount(q.tonGasUsdPerTon, 18);
  const paid = merchant && 'master' in merchant ? atomicAmount(merchant.walletPaidTon, 9) : 0n;
  if (funded && (!q.emulatedMessageHash || !hashPattern.test(q.emulatedMessageHash) || !rate || !gas || paid === undefined || paid > gas ||
      !/^(0|[1-9]\d*)\.\d{2}$/.test(q.tonFailureFeeCapUsd!) || atomicAmount(q.tonFailureFeeCapUsd!, 2) !== (gas - paid) * rate / 10n ** 25n ||
      atomicAmount(q.gasUsd, 27) !== gas * rate || advance <= 0n || advance > maxTonW5AdvanceNano)) throw new TypeError('Invalid TON fee authorization');
  const atoms = atomicAmount(q.payQuantity, token ? 6 : 9);
  if (!q.quoteIdx || !idxPattern.test(q.quoteIdx) || (!token && q.assetId !== 'ton-testnet:ton') || q.gasAssetId !== 'ton-testnet:ton' ||
      !q.walletFeePreview || !q.walletAddress || !q.tonRecipient || !/^0:[a-f0-9]{64}$/.test(q.tonRecipient) ||
      !q.tonAuthorizationHash || !hashPattern.test(q.tonAuthorizationHash) || !atoms || atoms >= (1n << 120n) ||
      (!funded && q.relayAttached !== (token ? '0.053' : '0.003')) || !q.maxGas || q.maxGas !== q.estimatedGas || !atomicAmount(q.maxGas, 9) ||
      !Number.isSafeInteger(q.tonValidUntil) || q.tonValidUntil! <= q.expiresAt / 1000 || q.tonValidUntil! > 0xffffffff ||
      !Number.isSafeInteger(q.tonUserSeqno) || q.tonUserSeqno! <= 0 || q.tonUserSeqno! > 0xffffffff) throw new TypeError('Invalid TON deposit terms');
  const { sender, payload } = tonPaymentPayload(q.walletAddress, q.tonRecipient, token, atoms, q.tonValidUntil!, q.tonUserSeqno!,
    q.tonJettonWalletCode, merchant && ('dexwallet:merchant:' + merchant.orderIdx));
  if (payload.hash().toString('hex') !== q.tonAuthorizationHash) throw new TypeError('TON payment differs from confirmed quote');
  if (merchant && 'master' in merchant) {
    const budget = fromNano(atomicAmount(merchant.changeNetworkTon!, 9)! + atomicAmount(merchant.changeReserveTon!, 9)!);
    const combined = 'chainUsd' in merchant;
    const fields = [combined ? 'DexWallet/combined-ton-usdt/1' : 'DexWallet/merchant-ton-usdt/1', merchant.orderIdx, q.quoteIdx, testJettonAsset, q.tonAuthorizationHash, q.emulatedMessageHash, combined ? merchant.chainUsd : merchant.amountUsd, merchant.usdPerUsdt, merchant.usdPerTon, merchant.totalUsdt, merchant.gasBudgetTon, merchant.walletPaidTon, merchant.failureBudgetUsd, merchant.changeReserveTon, budget, merchant.changeBudgetUsd, merchant.expiresAt];
    if (combined) fields.push(merchant.balanceUsd);
    return { user: payload.hash(), order: Buffer.from(sha256(new TextEncoder().encode(fields.join('/')))), sender };
  }
  if (merchant) {
    const combined = 'chainUsd' in merchant;
    const parts = combined ? [merchant.balanceUsd, merchant.chainUsd] : [merchant.amountUsd];
    const original = [combined ? 'DexWallet/combined-ton/1' : 'DexWallet/merchant-ton/1', merchant.orderIdx, q.quoteIdx, q.tonAuthorizationHash, q.emulatedMessageHash, ...parts, merchant.usdPerTon, merchant.failureBudgetUsd, merchant.changeBudgetTon, merchant.changeBudgetUsd, merchant.expiresAt].join('/');
    return { user: payload.hash(), order: Buffer.from(sha256(new TextEncoder().encode(original))), sender };
  }
  const domain = token ? testJettonAsset : 'ton-testnet/ton';
  const scope = q.beneficiaryIdx ? 'beneficiary-deposit/' + q.quoteIdx + '/' + q.beneficiaryIdx : 'self-deposit/' + q.quoteIdx;
  const authorization = [domain, scope, q.tonAuthorizationHash];
  if (funded) authorization.push(q.emulatedMessageHash!, q.tonGasUsdPerTon!, q.tonFailureFeeCapUsd!);
  const order = sha256(new TextEncoder().encode([funded ? 'DexWallet/2' : 'DexWallet/1', ...authorization].join('/')));
  return { user: payload.hash(), order: Buffer.from(order), sender };
}

export function merchantTonDigests(m: MerchantTONQuote) {
  if ('master' in m) return merchantJettonDigests(m);
  const rate = atomicAmount(m.usdPerTon, 18), amount = atomicAmount('chainUsd' in m ? m.chainUsd : m.amountUsd, 2), gas = atomicAmount(m.gasBudgetTon, 9), change = atomicAmount(m.changeBudgetTon ?? '', 9);
  if (!m.quoteIdx || !m.tonRecipient || !m.tonUserSeqno || !m.tonValidUntil || !m.tonAuthorizationHash || !m.emulatedMessageHash || !m.relayAttached || !beneficiaryID.test(m.orderIdx) || !rate || !amount || !gas || !change || !m.changeBudgetUsd || !/^\d+\.\d{2}$/.test(m.changeBudgetUsd) ||
      atomicAmount(m.changeBudgetUsd, 2) !== change * rate / 10n ** 25n) throw new TypeError('Invalid merchant TON terms');
  if ('chainUsd' in m) {
    const balance = atomicAmount(m.balanceUsd, 2);
    if (!balance || m.insufficientUsd || balance + amount !== atomicAmount(m.amountUsd, 2) ||
        balance + gas * rate / 10n ** 25n + change * rate / 10n ** 25n !== atomicAmount(m.requiredUsd, 2)) throw new TypeError('Invalid TON split authorization');
  }
  const principal = (amount * 10n ** 25n + rate - 1n) / rate;
  if (atomicAmount(m.principalTon, 9) !== principal || atomicAmount(m.totalTon, 9) !== principal + gas) throw new TypeError('Invalid merchant TON amount');
  return tonDigests({ assetId: nativeTonAsset, gasAssetId: nativeTonAsset, quoteIdx: m.quoteIdx, tonFailureFeeCapUsd: m.failureBudgetUsd,
    relayAttached: m.relayAttached, estimatedGas: m.gasBudgetTon, maxGas: m.gasBudgetTon, tonGasUsdPerTon: m.usdPerTon,
    emulatedMessageHash: m.emulatedMessageHash, gasUsd: m.gasUsd ?? '', payQuantity: m.totalTon, walletFeePreview: true,
    walletAddress: m.walletAddress, tonRecipient: m.tonRecipient, tonAuthorizationHash: m.tonAuthorizationHash,
    tonValidUntil: m.tonValidUntil, tonUserSeqno: m.tonUserSeqno, expiresAt: m.expiresAt }, m);
}

function merchantJettonDigests(m: MerchantTonUsdtPreviewData | MerchantCombinedTonUsdtPreviewData) {
  const usd = atomicAmount('chainUsd' in m ? m.chainUsd : m.amountUsd, 2), price = atomicAmount(m.usdPerUsdt, 18), rate = atomicAmount(m.usdPerTon, 18);
  const gas = atomicAmount(m.gasBudgetTon, 9), paid = atomicAmount(m.walletPaidTon, 9);
  const networkFee = atomicAmount(m.changeNetworkTon ?? '', 9), reserve = atomicAmount(m.changeReserveTon ?? '', 9);
  if (m.master !== testJettonMaster || !beneficiaryID.test(m.orderIdx) || !usd || !price || !rate || !gas || paid === undefined || paid > gas ||
      networkFee === undefined || reserve === undefined || !m.changeBudgetUsd || !/^\d+\.\d{2}$/.test(m.changeBudgetUsd) ||
      atomicAmount(m.changeBudgetUsd, 2) !== (networkFee + reserve) * rate / 10n ** 25n || !m.failureBudgetUsd ||
      !m.quoteIdx || !m.tonRecipient || !m.tonValidUntil || !m.tonUserSeqno || !m.tonAuthorizationHash || !m.emulatedMessageHash || !m.relayAttached || !m.tonJettonWalletCode)
    throw new TypeError('Invalid merchant USDT terms');
  if ('chainUsd' in m) {
    const balance = atomicAmount(m.balanceUsd, 2);
    if (!balance || m.insufficientUsd || balance + usd !== atomicAmount(m.amountUsd, 2) ||
        balance + (gas - paid) * rate / 10n ** 25n + (networkFee + reserve) * rate / 10n ** 25n !== atomicAmount(m.requiredUsd, 2))
      throw new TypeError('Invalid USDT split authorization');
  }
  const principal = (usd * 10n ** 22n + price - 1n) / price;
  const fee = (gas - paid) * rate / (1000n * price);
  if (atomicAmount(m.principalUsdt, 6) !== principal || atomicAmount(m.feeBudgetUsdt, 6) !== fee || atomicAmount(m.totalUsdt, 6) !== principal + fee)
    throw new TypeError('Invalid merchant USDT amount');
  return tonDigests({ assetId: testJettonAsset, gasAssetId: nativeTonAsset, quoteIdx: m.quoteIdx, tonFailureFeeCapUsd: m.failureBudgetUsd,
    relayAttached: m.relayAttached, estimatedGas: m.gasBudgetTon, maxGas: m.gasBudgetTon, tonGasUsdPerTon: m.usdPerTon,
    emulatedMessageHash: m.emulatedMessageHash, gasUsd: m.gasUsd ?? '', payQuantity: m.totalUsdt, walletFeePreview: true,
    walletAddress: m.walletAddress, tonRecipient: m.tonRecipient, tonAuthorizationHash: m.tonAuthorizationHash, tonJettonWalletCode: m.tonJettonWalletCode,
    tonValidUntil: m.tonValidUntil, tonUserSeqno: m.tonUserSeqno, expiresAt: m.expiresAt }, m);
}

export async function signMerchantTon(user: string, walletId: string, q: MerchantTONQuote, signal: AbortSignal) {
  const digest = merchantTonDigests(q);
  const check = () => { signal.throwIfAborted(); if (document.visibilityState === 'hidden' || Date.now() >= q.expiresAt) throw new WalletError('LOCAL_VIEW_CLOSED'); };
  check();
  const signatures = await signWithMaterial(user, walletId, signal, async material => {
    const key = await tonKey(material);
    try {
      check();
      if (!WalletContractV5R1.create({ publicKey: key.publicKey, walletId: network }).address.equals(digest.sender)) throw new WalletError('LOCAL_INVALID_SECRET');
      return { userSignature: sign(digest.user, key.secretKey).toString('hex'), orderSignature: sign(digest.order, key.secretKey).toString('hex') };
    } finally { key.secretKey.fill(0); }
  });
  check();
  return signatures;
}

async function tonKey(material: WalletMaterial) {
  if (material.tonVersion !== 'v5r1') throw new WalletError('LOCAL_INVALID_SECRET');
  return localTonKey(material);
}

export async function localTonKey(material: WalletMaterial) {
  if (material.scheme === 'ton') return mnemonicToPrivateKey(material.words.split(' '));
  const seed = await mnemonicToSeed(material.words, '');
  const root = HDKey.fromMasterSeed(seed), child = root.derive(DERIVATION.ton);
  const raw = Buffer.from(child.privateKey);
  try { return keyPairFromSeed(raw); }
  finally {
    raw.fill(0); seed.fill(0);
    for (const k of [root, child]) { k.privateKey.fill(0); k.chainCode.fill(0); }
  }
}
function orderData(value: unknown, idx: string, quote?: Pick<DepositQuoteData, 'assetId' | 'beneficiaryIdx'>) {
  const o = decodeData<TonDepositOrderData>(value);
  const cap = o.tonFailureFeeCapUsd, charged = o.tonFailureFeeChargedUsd, outcome = o.tonFailureFeeOutcome;
  const cents = (v: unknown) => typeof v === 'string' && /^(0|[1-9]\d*)\.\d{2}$/.test(v) ? atomicAmount(v, 2) : undefined;
  if ((cap !== undefined && cents(cap) === undefined) || (outcome === undefined) !== (charged === undefined) ||
      (outcome !== undefined && (cap === undefined || cents(charged) === undefined || cents(charged)! > cents(cap)! ||
        (outcome !== 'ordinary_failure' && charged !== '0.00') ||
        !(outcome === 'covered_on_chain' ? ['credited','review'].includes(o.state) :
          outcome === 'not_executed' ? o.state === 'review' : o.state === 'failed' && ['ordinary_failure','platform_fault','below_cent'].includes(outcome)))) ||
      (o.state === 'failed' && (!o.dispatchBodyHash || !o.actualFeeNano || o.receiveTxHash !== undefined || cap === undefined)))
    throw new TypeError('Invalid TON reserve receipt');
  if (o.assetId !== undefined && o.assetId !== nativeTonAsset && o.assetId !== testJettonAsset) throw new TypeError('Unknown TON deposit asset');
  if (quote) {
    if (o.beneficiaryIdx !== quote.beneficiaryIdx) throw new TypeError('Unexpected TON order beneficiary');
    // Earlier servers omitted the asset on self and native TON orders.
    if ((o.assetId !== undefined || (quote.beneficiaryIdx && quote.assetId === testJettonAsset)) && o.assetId !== quote.assetId)
      throw new TypeError('Unexpected TON order asset');
  }
  const amount = (v: unknown): v is string => typeof v === 'string' && /^(0|[1-9]\d*)$/.test(v);
  const jettonCosts = [o.jettonSenderFeeNano, o.jettonExcessNano, o.jettonReserveNano, o.relaySurplusNano];
  const hasJettonCosts = jettonCosts.some(v => v !== undefined);
  if (hasJettonCosts && (o.assetId === nativeTonAsset || !jettonCosts.every(amount) || o.jettonExcessNano === '0'))
    throw new TypeError('Invalid Jetton accounting');
  if (o.assetId === testJettonAsset && o.state === 'credited' && !hasJettonCosts)
    throw new TypeError('Missing Jetton accounting');
  if (o.nativeRelaySurplusNano !== undefined && (o.assetId !== nativeTonAsset || hasJettonCosts ||
      !o.receiveTxHash || !amount(o.actualFeeNano) || !amount(o.nativeRelaySurplusNano) || BigInt(o.nativeRelaySurplusNano) > maxTonW5AdvanceNano))
    throw new TypeError('Invalid native TON relay remainder');
  if (o.platformStorageNano !== undefined && !amount(o.platformStorageNano))
    throw new TypeError('Invalid TON platform storage');
  if (hasJettonCosts || o.platformStorageNano !== undefined || o.recoverableFeeNano !== undefined) {
    if ((!o.receiveTxHash && o.state !== 'failed') || !amount(o.actualFeeNano) || !amount(o.recoverableFeeNano)
        || (!hasJettonCosts && o.platformStorageNano === undefined)
        || BigInt(o.recoverableFeeNano) + BigInt(o.jettonSenderFeeNano ?? '0') + BigInt(o.platformStorageNano ?? '0') !== BigInt(o.actualFeeNano))
      throw new TypeError('Inconsistent TON network fee');
  }
  if ((o.beneficiaryIdx !== undefined && !beneficiaryID.test(o.beneficiaryIdx)) || o.quoteIdx !== idx || !['awaiting_signature','expired','accepted','signed','credited','review','failed'].includes(o.state) ||
      [o.dispatchBodyHash, o.receiveTxHash].some(h => h !== undefined && !hashPattern.test(h)) ||
      (o.actualFeeNano !== undefined && !/^[1-9]\d*$/.test(o.actualFeeNano)) ||
      (['signed','credited'].includes(o.state) && !o.dispatchBodyHash) ||
      (o.state === 'credited' ? !o.receiveTxHash || !o.actualFeeNano || !o.creditedUsd || !/^\d+\.\d{2}$/.test(o.creditedUsd) || o.creditedUsd === '0.00' : o.creditedUsd !== undefined))
    throw new TypeError('Invalid TON deposit order');
  return o;
}
export function getTonOrder(idx: string, signal: AbortSignal, quote?: Pick<DepositQuoteData, 'assetId' | 'beneficiaryIdx'>) {
  if (!idxPattern.test(idx)) throw new TypeError('Invalid TON quote ID');
  return userRequest(path + idx, v => orderData(v, idx, quote), { signal });
}
export async function authorizeTonDeposit(user: string, walletId: string, q: DepositQuoteData, deadline: number, signal: AbortSignal, onSubmit?: () => void) {
  const d = tonDepositDigests(q), idx = q.quoteIdx!;
  const original = await getTonOrder(idx, signal, q);
  if (original.tonFailureFeeCapUsd !== q.tonFailureFeeCapUsd) throw new TypeError('TON order reserve differs from quote');
  if (original.state !== 'awaiting_signature') return original;
  const check = () => {
    signal.throwIfAborted();
    if (document.visibilityState === 'hidden' || Date.now() >= deadline || Date.now() >= q.tonValidUntil! * 1000) throw new WalletError('LOCAL_VIEW_CLOSED');
  };
  check();
  const body = await signWithMaterial(user, walletId, signal, async m => {
    const key = await tonKey(m);
    try {
      check();
      if (!WalletContractV5R1.create({ publicKey: key.publicKey, walletId: network }).address.equals(d.sender)) throw new WalletError('LOCAL_VIEW_CLOSED');
      return { quoteIdx: idx, ...(q.tonFailureFeeCapUsd !== undefined && {tonFailureFeeCapUsd: q.tonFailureFeeCapUsd}), userSignature: sign(d.user, key.secretKey).toString('hex'), orderSignature: sign(d.order, key.secretKey).toString('hex') };
    } finally { key.secretKey.fill(0); }
  });
  check();
  onSubmit?.();
  const o = await userRequest(path + 'authorize', v => orderData(v, idx, q), { method: 'POST', body, signal });
  if (o.tonFailureFeeCapUsd !== q.tonFailureFeeCapUsd || o.state === 'awaiting_signature' || o.state === 'expired') throw new TypeError('Missing TON authorization');
  return o;
}
