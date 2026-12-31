import { decodeData } from '@dexwallet/api-client';
import type { BaseEthWithdrawalPreviewData, BaseUsdcWithdrawalPreviewData, NileTrxWithdrawalPreviewData, TonUsdtWithdrawalPreviewData, TonWithdrawalPreviewData, WithdrawalChannelData, WithdrawalData, WithdrawalListData } from '@dexwallet/api-contract/platform';
import { solanaAssetSymbol, solanaDepositSOL, solanaDepositUSDC } from './solana-assets';
import { userRequest } from './account';
import { nativeTonAsset, testJettonAsset } from '../app/native/chain-transfer/ton-deposit-asset';
import { cents } from './transfers';

import { nileDepositTRX, nileDepositUSDT } from './tron-assets';
export { nileDepositTRX as withdrawalNileTRX, nileDepositUSDT as withdrawalNileUSDT };

const withdrawalPreviewTimeoutMs = 30_000;
export const withdrawalBaseUSDC = 'base-sepolia:usdc';
export const withdrawalBaseETH = 'base-sepolia:eth';
export const withdrawalPath = '/v1/user/withdrawals';
export { solanaDepositSOL as withdrawalSOL, solanaDepositUSDC as withdrawalUSDC };
const withdrawalFailureRule = 'a05_sol_failure_v1';
export const jettonSuccessRule = 'a05_ton_usdt_success_v1';
const jettonFailureRule = 'a05_ton_usdt_failure_v1';
const jettonStorageRule = 'a05_ton_usdt_storage_v1';
const nileFeeRule = 'a05_nile_trx_v1';
const baseFeeRule = 'a05_base_eth_v1';
const baseUSDCFeeRule = 'a05_base_usdc_v1';
const tokenFeeRules = { USDC: 'a05_usdc_failure_v1', USDT: 'a05_test_usdt_failure_v1' } as const;
const usd = /^(0|[1-9]\d*)\.\d{2}$/;
const amount = /^(0|[1-9]\d*)(\.\d+)?$/;
function atomicUnits(value: string, decimals: number) {
  const [whole, fraction = ''] = value.split('.');
  return BigInt(whole + fraction.padEnd(decimals, '0'));
}
function firstReceiptFee(value: unknown) {
  if (value === undefined || value === '' || value === '0') return;
  if (typeof value !== 'string' || !amount.test(value)) throw new TypeError('Invalid first receipt fee');
  return /[1-9]/.test(value) ? value : undefined;
}
function checked(row: WithdrawalData): WithdrawalData {
  const jetton = row?.assetId === testJettonAsset;
  const ton = row?.assetId === nativeTonAsset;
  const nileToken = row?.assetId === nileDepositUSDT;
  const nile = nileToken || row?.assetId === nileDepositTRX;
  const token = row?.assetId === withdrawalBaseUSDC;
  const base = token || row?.assetId === withdrawalBaseETH;
  const symbol = jetton ? 'USDT' : ton ? 'TON' : nileToken ? 'USDT' : nile ? 'TRX' : token ? 'USDC' : base ? 'ETH' : solanaAssetSymbol(row?.assetId);
  const address = ton || jetton ? /^0:[0-9a-f]{64}$/ : nile ? /^T[1-9A-HJ-NP-Za-km-z]{33}$/ : base ? /^0x[0-9a-f]{40}$/ : /^[1-9A-HJ-NP-Za-km-z]{32,44}$/;
  const quantity = nile ? /^(0|[1-9]\d*)(\.\d{1,6})?$/ : base ? /^(0|[1-9]\d*)(\.\d{1,18})?$/ : /^(0|[1-9]\d*)(\.\d{1,9})?$/;
  if (!row || !/^0[0-9]{16,19}$/.test(row.idx) || !['test_sheet', 'kraken'].includes(row.rateSource) || !symbol || !address.test(row.recipient) ||
      ![row.netQuantity,row.feeQuantity,row.totalUsd,row.feeUsd,row.usdPerCoin].every(x => typeof x === 'string' && amount.test(x) && /[1-9]/.test(x)) ||
      !/^\d+\.\d{2}$/.test(row.totalUsd) || ![row.feeQuantity, row.netQuantity].every(x => quantity.test(x)) ||
      !Number.isSafeInteger(row.expiresAt) || !['quoted','pending_review','ready','expired','cancelled','rejected','executing','completed','requote','failure_review','failed'].includes(row.status)) throw new TypeError('Invalid withdrawal receipt');
  const failed = row.status === 'failure_review' || row.status === 'failed';
  const expectedRule = jetton ? jettonFailureRule : symbol === 'TON' ? 'a05_ton_native_v1' : nileToken ? 'a05_nile_usdt_v1' : symbol === 'TRX' ? nileFeeRule : token ? baseUSDCFeeRule : symbol === 'ETH' ? baseFeeRule : symbol === 'SOL' ? withdrawalFailureRule : tokenFeeRules[symbol];
  const legacyJetton = jetton && row.failureFeeRule === undefined;
  if (jetton && (![jettonStorageRule, jettonSuccessRule].includes(row.storageFundingRule ?? '') || !['first', 'existing'].includes(row.jettonReceipt ?? '') ||
      !['active', 'uninit', 'nonexist'].includes(row.tonRecipientState ?? '') || ((failed || ['completed','executing'].includes(row.status) || !legacyJetton) && row.storageFundingRule !== jettonSuccessRule) ||
      !quantity.test(row.estimatedStorageTon ?? '') || !amount.test(row.estimatedStorageUsd ?? '') ||
      !quantity.test(row.estimatedFeeQuantity ?? '') || !/[1-9]/.test(row.estimatedFeeQuantity!) ||
      atomicUnits(row.estimatedStorageTon!, 9) + atomicUnits(row.estimatedFeeQuantity!, 9) > atomicUnits(row.feeQuantity, 9) ||
      /[1-9]/.test(row.estimatedStorageTon!) !== /[1-9]/.test(row.estimatedStorageUsd!) ||
      !usd.test(row.estimatedDebitUsd ?? '') || cents(row.estimatedDebitUsd!)! > cents(row.totalUsd)!)) throw new TypeError('Invalid TON USDT order terms');
  if (jetton && row.status === 'completed' && (!/^[0-9a-f]{64}$/.test(row.tonReceiptHash ?? '') ||
      !quantity.test(row.actualStorageTon ?? '') || !amount.test(row.actualStorageUsd ?? '') ||
      /[1-9]/.test(row.actualStorageTon!) !== /[1-9]/.test(row.actualStorageUsd!))) throw new TypeError('Invalid finalized Jetton receipt');
  if (ton && (!['active','uninit','nonexist'].includes(row.tonRecipientState ?? '') ||
      !quantity.test(row.estimatedGainTon ?? '') || !quantity.test(row.estimatedRecipientFeeTon ?? '') ||
      !/[1-9]/.test(row.estimatedGainTon!) ||
      atomicUnits(row.estimatedGainTon!, 9) + atomicUnits(row.estimatedRecipientFeeTon!, 9) !== atomicUnits(row.netQuantity, 9))) throw new TypeError('Invalid TON receiving estimate');
  if (ton && row.status === 'completed' && (!/^[0-9a-f]{64}$/.test(row.tonReceiptHash ?? '') ||
      !quantity.test(row.actualRecipientFeeTon ?? '') || !/^-?(0|[1-9]\d*)(\.\d{1,9})?$/.test(row.actualGainTon ?? '') ||
      atomicUnits(row.actualGainTon!, 9) + atomicUnits(row.actualRecipientFeeTon!, 9) !== atomicUnits(row.netQuantity, 9))) throw new TypeError('Invalid finalized TON receipt');
  if (nileToken && (![row.estimatedEnergyTrx, row.estimatedBandwidthTrx, row.estimatedFeeQuantity].every(v => typeof v === 'string' && quantity.test(v)) ||
      atomicUnits(row.estimatedEnergyTrx!, 6) + atomicUnits(row.estimatedBandwidthTrx!, 6) !== atomicUnits(row.estimatedFeeQuantity!, 6))) throw new TypeError('Invalid Nile resource estimate');
  if (!ton && symbol !== 'TRX' && symbol !== 'SOL' && symbol !== 'ETH' && (!row.gasUsdPerCoin || !amount.test(row.gasUsdPerCoin) || !/[1-9]/.test(row.gasUsdPerCoin) ||
      !/^(0|[1-9]\d*)(\.\d{1,6})?$/.test(row.netQuantity) || (!legacyJetton && row.failureFeeRule !== expectedRule))) throw new TypeError('Invalid token withdrawal terms');
  if (row.failureFeeRule && row.failureFeeRule !== expectedRule) throw new TypeError('Unknown withdrawal fee terms');
  if ((base || nile || ton || jetton) && ((!legacyJetton && row.failureFeeRule !== expectedRule) || !quantity.test(row.estimatedFeeQuantity ?? '') || !usd.test(row.estimatedDebitUsd ?? '') ||
      (row.status === 'completed' && (!quantity.test(row.actualFeeQuantity ?? '') || !usd.test(row.chargedUsd ?? '') || !usd.test(row.returnedUsd ?? ''))))) throw new TypeError('Invalid withdrawal fee terms');
  if (row.actualAtaFundingUsd !== undefined && (base || nile || symbol === 'SOL' || row.status !== 'completed' ||
      !amount.test(row.actualAtaFundingUsd) || !usd.test(row.chargedUsd ?? '') || !usd.test(row.returnedUsd ?? ''))) throw new TypeError('Invalid Solana account funding settlement');
  if ((base || nile || ton || jetton || row.actualAtaFundingUsd !== undefined) && row.status === 'completed') {
    const charged = cents(row.chargedUsd!), returned = cents(row.returnedUsd!);
    if (charged === undefined || returned === undefined || charged + returned !== cents(row.totalUsd)) throw new TypeError('Inconsistent USD settlement');
  }
  if ((ton || jetton) && failed && !/^[0-9a-f]{64}$/.test(row.tonReceiptHash ?? '')) throw new TypeError('Missing failed TON transaction');
  if (failed && (!Number.isSafeInteger(row.failureSlot) || !(row.failureSlot! > 0) ||
      ![row.failureActualFeeQuantity, row.failureActualFeeUsd].every(x => typeof x === 'string' && amount.test(x)) ||
      ![row.failureUserFeeUsd, row.failureHeldUsd, row.failureReturnedUsd].every(x => typeof x === 'string' && usd.test(x)) ||
      (row.status === 'failed' ? (typeof row.failurePlatformCostUsd !== 'string' || !amount.test(row.failurePlatformCostUsd)) || !['no_charge','ordinary_failure','platform_fault'].includes(row.failureDecision ?? '') : !!row.failureDecision))) throw new TypeError('Invalid failed withdrawal');
  const feeDetails = [row.failurePlatformWasteUsd, row.failurePlatformStorageUsd, row.failureOutsideAuthorizationUsd, row.failureRoundingUsd, row.orderRoundingUsd, row.outsideFeeBudgetQuantity, row.outsideAccountFundingSol];
  if (feeDetails.some(v => v !== undefined && (typeof v !== 'string' || !amount.test(v)))) throw new TypeError('Invalid network fee breakdown');
  const signed = failed || row.status === 'executing' || row.status === 'completed';
  const signature = nile || ton || jetton ? /^[0-9a-f]{64}$/ : base ? /^0x[0-9a-f]{64}$/ : /^[1-9A-HJ-NP-Za-km-z]{64,88}$/;
  if (signed ? !signature.test(row.txSignature ?? '') : !!row.txSignature) throw new TypeError('Invalid withdrawal signature');
  const {firstReceiptFeeUsd, ...order} = row;
  const fee = firstReceiptFee(firstReceiptFeeUsd);
  return fee ? {...order, firstReceiptFeeUsd: fee} : order;
}
export function withdrawalOrder(path: string, signal: AbortSignal, post?: object, expected?: string) {
  return userRequest(withdrawalPath + path, raw => {
    const row = checked(decodeData<WithdrawalData>(raw));
    if (expected && row.idx !== expected) throw new TypeError('Unexpected withdrawal');
    return row;
  }, post === undefined ? { signal } : { method: 'POST', body: post, signal, ...(path === '/quote' ? { timeoutMs: withdrawalPreviewTimeoutMs } : {}) });
}
export function sameWithdrawal(original: WithdrawalData, result: WithdrawalData) {
  return original.idx === result.idx && original.assetId === result.assetId && original.recipient === result.recipient &&
    original.totalUsd === result.totalUsd && original.netQuantity === result.netQuantity &&
    original.feeQuantity === result.feeQuantity && original.feeUsd === result.feeUsd &&
    original.usdPerCoin === result.usdPerCoin && original.gasUsdPerCoin === result.gasUsdPerCoin &&
    original.failureFeeRule === result.failureFeeRule && original.storageFundingRule === result.storageFundingRule;
}

export function getWithdrawal(idx: string, signal: AbortSignal) {
  if (!/^0\d{16,19}$/.test(idx)) return Promise.reject<WithdrawalData>(new TypeError('Invalid withdrawal ID'));
  return withdrawalOrder('/' + idx, signal, undefined, idx);
}

export function withdrawalHistory(before: string, signal: AbortSignal) {
  return userRequest(withdrawalPath + (before ? '?before=' + encodeURIComponent(before) : ''), raw => {
    const data = decodeData<WithdrawalListData>(raw);
    if (!Array.isArray(data.items) || (data.nextCursor && data.nextCursor !== data.items.at(-1)?.idx)) throw new TypeError('Invalid withdrawal history');
    return { ...data, items: data.items.map(checked) };
  }, {signal});
}

export function readWithdrawalChannel(signal:AbortSignal) {
  return userRequest('/v1/user/withdrawal-channel', raw=>{
    const c=decodeData<WithdrawalChannelData>(raw);
    if (c.tonUsdtEnabled !== undefined && (typeof c.tonUsdtEnabled !== 'boolean' || c.tonUsdtEnabled && !c.tonUsdtPreviewEnabled)) throw new TypeError('Invalid TON USDT order channel');
    if (c.tonUsdtPreviewEnabled !== undefined && (typeof c.tonUsdtPreviewEnabled !== 'boolean' || c.tonUsdtPreviewEnabled && !c.tonPreviewEnabled)) throw new TypeError('Invalid TON USDT preview channel');
    if (c.tonEnabled !== undefined && (typeof c.tonEnabled !== 'boolean' || c.tonEnabled && !c.tonPreviewEnabled)) throw new TypeError('Invalid TON order channel');
    if (c.tonPreviewEnabled !== undefined && typeof c.tonPreviewEnabled !== 'boolean') throw new TypeError('Invalid TON preview channel');
    if (c.nileUsdtEnabled !== undefined && (typeof c.nileUsdtEnabled !== 'boolean' || c.nileUsdtEnabled && !c.nileTrxPreviewEnabled)) throw new TypeError('Invalid Nile USDT channel');
    if (c.nileTrxEnabled !== undefined && (typeof c.nileTrxEnabled !== 'boolean' || c.nileTrxEnabled && !c.nileTrxPreviewEnabled)) throw new TypeError('Invalid Nile withdrawal channel');
    if (c.nileTrxPreviewEnabled !== undefined && typeof c.nileTrxPreviewEnabled !== 'boolean') throw new TypeError('Invalid Nile TRX channel');
    if (c.baseUsdcEnabled !== undefined && (typeof c.baseUsdcEnabled !== 'boolean' || c.baseUsdcEnabled && !c.baseUsdcPreviewEnabled)) throw new TypeError('Invalid Base USDC channel');
    if (c.baseUsdcPreviewEnabled !== undefined && typeof c.baseUsdcPreviewEnabled !== 'boolean') throw new TypeError('Invalid Base USDC channel');
    if(typeof c.available!=='boolean' || (c.baseEthEnabled !== undefined && (typeof c.baseEthEnabled !== 'boolean' || c.baseEthEnabled && !c.baseEthPreviewEnabled)) || (c.baseEthPreviewEnabled !== undefined && typeof c.baseEthPreviewEnabled !== 'boolean') || ((c.available || c.tonPreviewEnabled || c.baseEthPreviewEnabled || c.baseUsdcPreviewEnabled || c.nileTrxPreviewEnabled) && (!c.minUsd || !c.maxUsd || !amount.test(c.minUsd) || !amount.test(c.maxUsd)))) throw new TypeError('Invalid withdrawal limits');
    if (c.minUsd !== undefined && c.maxUsd !== undefined) {
      const min = cents(c.minUsd), max = cents(c.maxUsd);
      if (min === undefined || max === undefined || min > max || max === 0n) throw new TypeError('Invalid USD withdrawal range');
    }
    if (c.usdcEnabled !== undefined && typeof c.usdcEnabled !== 'boolean') throw new TypeError('Invalid USDC withdrawal channel');
    if (c.testUsdtAssetId !== undefined && solanaAssetSymbol(c.testUsdtAssetId) !== 'USDT') throw new TypeError('Invalid test USDT mint');
    return c;
  },{signal});
}

export function previewBaseWithdrawal(asset: typeof withdrawalBaseETH | typeof withdrawalBaseUSDC, recipient: string, totalUsd: string, signal: AbortSignal) {
  const token = asset === withdrawalBaseUSDC;
  return userRequest(withdrawalPath + (token ? '/base-usdc-preview' : '/base-eth-preview'), raw => {
    const q = decodeData<BaseEthWithdrawalPreviewData | BaseUsdcWithdrawalPreviewData>(raw);
    const net = token && 'netUsdc' in q ? q.netUsdc : !token && 'netEth' in q ? q.netEth : '';
    const usdPerUsdc = 'usdPerUsdc' in q ? q.usdPerUsdc : undefined;
    if (token && (typeof usdPerUsdc !== 'string' || !amount.test(usdPerUsdc) || !/[1-9]/.test(usdPerUsdc) ||
        !/^(0|[1-9]\d*)(\.\d{1,6})?$/.test(net))) throw new TypeError('Invalid Base USDC terms');
    const [whole, fraction = ''] = totalUsd.split('.');
    if (q.recipient !== recipient.toLowerCase() || !/^0x[0-9a-f]{40}$/.test(q.recipient) ||
        q.totalUsd !== whole + '.' + fraction.padEnd(2, '0') || !usd.test(q.estimatedDebitUsd) ||
        ![net, q.estimatedFeeEth, q.feeBudgetEth].every(x => typeof x === 'string' && /^(0|[1-9]\d*)(\.\d{1,18})?$/.test(x) && /[1-9]/.test(x)) ||
        typeof q.usdPerEth !== 'string' || !amount.test(q.usdPerEth) || !/[1-9]/.test(q.usdPerEth) || !['test_sheet', 'kraken'].includes(q.rateSource) ||
        !Number.isSafeInteger(q.expiresAt)) throw new TypeError('Invalid Base withdrawal preview');
    return { firstReceiptFeeUsd: firstReceiptFee('firstReceiptFeeUsd' in q ? q.firstReceiptFeeUsd : undefined), net, usdPerUsdc, fee: q.estimatedFeeEth, budget: q.feeBudgetEth, nativeRate: q.usdPerEth,
      estimatedDebitUsd: q.estimatedDebitUsd, expiresAt: q.expiresAt, rateSource: q.rateSource };
  }, { method: 'POST', body: { recipient, totalUsd }, signal, timeoutMs: withdrawalPreviewTimeoutMs });
}

export function previewNileWithdrawal(recipient: string, totalUsd: string, signal: AbortSignal) {
  return userRequest(withdrawalPath + '/nile-trx-preview', raw => {
    const q = decodeData<NileTrxWithdrawalPreviewData>(raw);
    const [whole, fraction = ''] = totalUsd.split('.');
    const trx = /^(0|[1-9]\d{0,12})(\.\d{1,6})?$/;
    if (q.recipient !== recipient || !/^T[1-9A-HJ-NP-Za-km-z]{33}$/.test(q.recipient) ||
        q.totalUsd !== whole + '.' + fraction.padEnd(2, '0') || !usd.test(q.estimatedDebitUsd) ||
        ![q.netTrx, q.estimatedFeeTrx, q.feeBudgetTrx].every(v => typeof v === 'string' && trx.test(v)) ||
        !/[1-9]/.test(q.netTrx) || !/[1-9]/.test(q.feeBudgetTrx) ||
        typeof q.usdPerTrx !== 'string' || !amount.test(q.usdPerTrx) || !/[1-9]/.test(q.usdPerTrx) ||
        !Number.isSafeInteger(q.expiresAt) || !['test_sheet', 'kraken'].includes(q.rateSource)) throw new TypeError('Invalid Nile withdrawal preview');
    return { firstReceiptFeeUsd:firstReceiptFee(q.firstReceiptFeeUsd), net: q.netTrx, usdPerUsdc: undefined, fee: q.estimatedFeeTrx, budget: q.feeBudgetTrx, nativeRate: q.usdPerTrx,
      estimatedDebitUsd: q.estimatedDebitUsd, expiresAt: q.expiresAt, rateSource: q.rateSource };
  }, {method: 'POST', body: {recipient, totalUsd}, signal, timeoutMs: withdrawalPreviewTimeoutMs});
}

export function previewTonWithdrawal(recipient: string, totalUsd: string, publicKey: string, signal: AbortSignal) {
  return userRequest(withdrawalPath + '/ton-preview', raw => {
    const q = decodeData<TonWithdrawalPreviewData>(raw);
    const [whole, fraction = ''] = totalUsd.split('.');
    const quantities = [q.sentTon, q.estimatedGainTon, q.recipientFeeTon, q.platformFeeTon, q.feeBudgetTon];
    if (q.recipient !== recipient || !['active', 'uninit', 'nonexist'].includes(q.recipientState) || (q.recipientState !== 'active' && !publicKey) ||
        q.totalUsd !== whole + '.' + fraction.padEnd(2, '0') || !usd.test(q.estimatedDebitUsd) || cents(q.estimatedDebitUsd)! > cents(q.totalUsd)! ||
        !quantities.every(v => typeof v === 'string' && /^(0|[1-9]\d{0,18})(\.\d{1,9})?$/.test(v)) ||
        typeof q.usdPerTon !== 'string' || !amount.test(q.usdPerTon) || !/[1-9]/.test(q.usdPerTon) ||
        !Number.isSafeInteger(q.expiresAt) || !['test_sheet', 'kraken'].includes(q.rateSource)) throw new TypeError('Invalid TON withdrawal preview');
    const nano = (v: string) => { const [whole, part = ''] = v.split('.'); return BigInt(whole + part.padEnd(9, '0')); };
    if (nano(q.estimatedGainTon) <= 0n || nano(q.estimatedGainTon) + nano(q.recipientFeeTon) !== nano(q.sentTon) ||
        nano(q.platformFeeTon) > nano(q.feeBudgetTon)) throw new TypeError('Inconsistent TON fee estimate');
    return { firstReceiptFeeUsd:undefined, net: q.estimatedGainTon, usdPerUsdc: undefined, fee: q.platformFeeTon, budget: q.feeBudgetTon, nativeRate: q.usdPerTon,
      estimatedDebitUsd: q.estimatedDebitUsd, expiresAt: q.expiresAt, rateSource: q.rateSource,
      ton: { sent: q.sentTon, recipientFee: q.recipientFeeTon, state: q.recipientState } };
  }, { method: 'POST', body: { recipient, totalUsd, ...(publicKey ? { publicKey } : {}) }, signal, timeoutMs: withdrawalPreviewTimeoutMs });
}

export function previewTonUsdtWithdrawal(recipient: string, totalUsd: string, publicKey: string, signal: AbortSignal) {
  return userRequest(withdrawalPath + '/ton-usdt-preview', raw => {
    const q = decodeData<TonUsdtWithdrawalPreviewData>(raw);
    const [whole, fraction = ''] = totalUsd.split('.');
    const tonAmount = /^(0|[1-9]\d{0,18})(\.\d{1,9})?$/;
    if (q.recipient !== recipient || q.totalUsd !== whole + '.' + fraction.padEnd(2, '0') ||
        typeof q.firstReceipt !== 'boolean' || !usd.test(q.estimatedDebitUsd) || cents(q.estimatedDebitUsd)! > cents(q.totalUsd)! ||
        typeof q.netUsdt !== 'string' || !/^(0|[1-9]\d*)(\.\d{1,6})?$/.test(q.netUsdt) || !/[1-9]/.test(q.netUsdt) ||
        ![q.usdPerUsdt, q.usdPerTon].every(x => typeof x === 'string' && amount.test(x) && /[1-9]/.test(x)) ||
        ![q.networkFeeTon, q.accountFundingTon, q.feeBudgetTon].every(x => typeof x === 'string' && tonAmount.test(x)) ||
        typeof q.accountFundingUsd !== 'string' || !amount.test(q.accountFundingUsd) ||
        !Number.isSafeInteger(q.expiresAt) || !['test_sheet', 'kraken'].includes(q.rateSource)) throw new TypeError('Invalid TON USDT estimate');
    const network = atomicUnits(q.networkFeeTon, 9), funding = atomicUnits(q.accountFundingTon, 9);
    if (network === 0n || network + funding > atomicUnits(q.feeBudgetTon, 9) ||
        (funding > 0n) !== /[1-9]/.test(q.accountFundingUsd)) throw new TypeError('Inconsistent TON USDT fee budget');
    return { firstReceiptFeeUsd: undefined, usdPerUsdc: undefined, net: q.netUsdt, fee: q.networkFeeTon, budget: q.feeBudgetTon,
      nativeRate: q.usdPerTon, rateSource: q.rateSource, expiresAt: q.expiresAt, estimatedDebitUsd: q.estimatedDebitUsd,
      jetton: {usdRate:q.usdPerUsdt, first:q.firstReceipt, funding:funding > 0n ? q.accountFundingTon : undefined, fundingUsd:q.accountFundingUsd} };
  }, {method:'POST',body:{recipient, totalUsd, ...(publicKey ? {publicKey} : {})},signal,timeoutMs:withdrawalPreviewTimeoutMs});
}
