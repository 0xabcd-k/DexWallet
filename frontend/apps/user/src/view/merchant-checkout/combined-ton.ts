import { decodeData } from '@dexwallet/api-client';
import type { MerchantCombinedTonPreviewData, MerchantCombinedTonPreviewRequest } from '@dexwallet/api-contract/platform';
import { userRequest } from '../../api/account';
import { cents } from '../../api/transfers';
import { atomicAmount } from '../../app/native/chain-transfer/api';

const tonDecimals = 9;
const priceDecimals = 18;
// One cent in the product of nanoton and the scaled USD/TON price.
const centScale = 10n ** BigInt(tonDecimals + priceDecimals - 2);

export async function previewCombinedTon(body: MerchantCombinedTonPreviewRequest, total: string, signal: AbortSignal) {
  const q = await userRequest('/v1/user/merchant-checkout/preview-combined-ton', decodeData<MerchantCombinedTonPreviewData>,
    { method: 'POST', body, signal, timeoutMs: 30_000 });
  const balance = cents(q.balanceUsd), chain = cents(q.chainUsd);
  if (q.amountUsd !== total || !balance || !chain || balance !== cents(body.balanceUsd) || balance + chain !== cents(total) ||
      typeof q.insufficientUsd !== 'boolean' || 'quoteIdx' in q) throw new Error('Invalid TON split');

  const price = atomicAmount(q.usdPerTon, priceDecimals), principal = atomicAmount(q.principalTon, tonDecimals);
  const gas = atomicAmount(q.simulatedGasTon, tonDecimals), budget = atomicAmount(q.gasBudgetTon, tonDecimals);
  const change = atomicAmount(q.changeBudgetTon, tonDecimals);
  if (!price || !principal || !gas || !budget || !change || gas > budget ||
      principal !== (chain * centScale + price - 1n) / price || atomicAmount(q.totalTon, tonDecimals) !== principal + budget) {
    throw new Error('Invalid TON wallet total');
  }
  const failureUsd = budget * price / centScale, changeUsd = change * price / centScale;
  if (cents(q.failureBudgetUsd) !== failureUsd || cents(q.changeBudgetUsd) !== changeUsd ||
      cents(q.requiredUsd) !== balance + failureUsd + changeUsd) throw new Error('Invalid TON fee budgets');
  return { ...q, split: { balanceUsd: q.balanceUsd, insufficientUsd: q.insufficientUsd } };
}
