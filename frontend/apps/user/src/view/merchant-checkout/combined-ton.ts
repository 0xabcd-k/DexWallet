import { decodeData } from '@dexwallet/api-client';
import type { MerchantCombinedTonPreviewData, MerchantCombinedTonPreviewRequest, MerchantCombinedTonUsdtPreviewData } from '@dexwallet/api-contract/platform';
import { userRequest } from '../../api/account';
import { cents } from '../../api/transfers';
import { atomicAmount } from '../../app/native/chain-transfer/api';
import { testJettonMaster } from '../../app/native/chain-transfer/ton-deposit-asset';

const tonDecimals = 9;
const usdtDecimals = 6;
const priceDecimals = 18;
// One cent in the product of nanoton and the scaled USD/TON price.
const centScale = 10n ** BigInt(tonDecimals + priceDecimals - 2);

export async function previewCombinedTon(body: MerchantCombinedTonPreviewRequest, total: string, signal: AbortSignal, offer = false) {
  const path = offer ? 'offer-combined-ton' : 'preview-combined-ton';
  const q = await userRequest('/v1/user/merchant-checkout/' + path, decodeData<MerchantCombinedTonPreviewData>,
    { method: 'POST', body, signal, timeoutMs: 30_000 });
  return validateCombinedTon(q, total, body.balanceUsd, offer);
}

export function validateCombinedTon(q: MerchantCombinedTonPreviewData, total: string, requested: string, offer: boolean) {
  if (offer && !q.insufficientUsd) {
    if (!q.quoteIdx || !/^[a-f0-9]{32}$/.test(q.quoteIdx) || !q.tonRecipient || !q.tonAuthorizationHash || !q.emulatedMessageHash ||
        !q.gasUsd || !q.relayAttached || !q.tonUserSeqno || !q.tonValidUntil) throw new Error('Missing W5 payment terms');
  } else if ('quoteIdx' in q) throw new Error('Unexpected TON offer');
  const { balance, chain } = splitAmounts(q, total, requested);
  const price = atomicAmount(q.usdPerTon, priceDecimals), principal = atomicAmount(q.principalTon, tonDecimals);
  const gas = atomicAmount(q.simulatedGasTon, tonDecimals), budget = atomicAmount(q.gasBudgetTon, tonDecimals);
  const change = atomicAmount(q.changeBudgetTon, tonDecimals);
  if (!price || !principal || !gas || !budget || !change || gas > budget ||
      principal !== (chain * centScale + price - 1n) / price || atomicAmount(q.totalTon, tonDecimals) !== principal + budget) {
    throw new Error('Invalid TON wallet total');
  }
  return checkedBudgets(q, balance, budget * price, change * price);
}

type TonSplit = MerchantCombinedTonPreviewData | MerchantCombinedTonUsdtPreviewData;

function splitAmounts(q: TonSplit, total: string, requested: string) {
  const balance = cents(q.balanceUsd), chain = cents(q.chainUsd);
  if (q.amountUsd !== total || !balance || !chain || balance !== cents(requested) || balance + chain !== cents(total) ||
      typeof q.insufficientUsd !== 'boolean') throw new Error('Invalid TON split');
  return { balance, chain };
}

function checkedBudgets<T extends TonSplit>(q: T, balance: bigint, failureCost: bigint, changeCost: bigint) {
  const failureUsd = failureCost / centScale, changeUsd = changeCost / centScale;
  if (cents(q.failureBudgetUsd) !== failureUsd || cents(q.changeBudgetUsd) !== changeUsd ||
      cents(q.requiredUsd) !== balance + failureUsd + changeUsd) throw new Error('Invalid TON fee budgets');
  return { ...q, split: { balanceUsd: q.balanceUsd, insufficientUsd: q.insufficientUsd } };
}

export async function previewCombinedTonUsdt(body: MerchantCombinedTonPreviewRequest, total: string, signal: AbortSignal, offer = false) {
  const path = offer ? 'offer-combined-ton-usdt' : 'preview-combined-ton-usdt';
  const q = await userRequest('/v1/user/merchant-checkout/' + path, decodeData<MerchantCombinedTonUsdtPreviewData>,
    { method: 'POST', body, signal, timeoutMs: 30_000 });
  return validateCombinedTonUsdt(q, total, body.balanceUsd, offer);
}

export function validateCombinedTonUsdt(q: MerchantCombinedTonUsdtPreviewData, total: string, requested: string, offer: boolean) {
  if (q.master !== testJettonMaster) throw new Error('Unexpected test USDT master');
  if (offer && !q.insufficientUsd) {
    if (!q.quoteIdx || !/^[a-f0-9]{32}$/.test(q.quoteIdx) || !q.tonRecipient || !q.tonAuthorizationHash || !q.emulatedMessageHash ||
        !q.gasUsd || !q.relayAttached || !q.tonUserSeqno || !q.tonValidUntil || !q.tonJettonWalletCode) throw new Error('Missing W5 Jetton payment terms');
  } else if ('quoteIdx' in q || 'tonAuthorizationHash' in q || 'tonRecipient' in q) throw new Error('Unexpected test USDT payment terms');
  const { balance, chain } = splitAmounts(q, total, requested);
  const price = atomicAmount(q.usdPerUsdt, priceDecimals), rate = atomicAmount(q.usdPerTon, priceDecimals);
  const gas = atomicAmount(q.simulatedGasTon, tonDecimals), budget = atomicAmount(q.gasBudgetTon, tonDecimals);
  const paid = atomicAmount(q.walletPaidTon, tonDecimals), network = atomicAmount(q.changeNetworkTon, tonDecimals);
  const reserve = atomicAmount(q.changeReserveTon, tonDecimals);
  if (!price || !rate || !gas || !budget || gas > budget || paid === undefined || paid > gas || network === undefined ||
      reserve === undefined || atomicAmount(q.platformReserveTon, tonDecimals) === undefined ||
      atomicAmount(q.changeNetworkUsd, tonDecimals + priceDecimals) !== network * rate) {
    throw new Error('Invalid TON costs for test USDT');
  }
  // Round principal up and recoverable fees down, independently, in six-decimal Jetton units.
  const scale = 10n ** BigInt(tonDecimals - usdtDecimals);
  const principal = (chain * (centScale / scale) + price - 1n) / price;
  const recoverable = (budget - paid) * rate;
  const fee = recoverable / (scale * price);
  if (atomicAmount(q.principalUsdt, usdtDecimals) !== principal || atomicAmount(q.feeBudgetUsdt, usdtDecimals) !== fee ||
      atomicAmount(q.totalUsdt, usdtDecimals) !== principal + fee || (fee > 0n ? network === 0n : network + reserve !== 0n)) {
    throw new Error('Invalid test USDT wallet total or change estimate');
  }
  return checkedBudgets(q, balance, recoverable, (network + reserve) * rate);
}
