import { decodeData } from '@dexwallet/api-client';
import type {
  MerchantCombinedNilePreviewRequest, MerchantCombinedNileTrxPreviewData, MerchantCombinedNileUsdtPreviewData,
} from '@dexwallet/api-contract/platform';
import { userRequest } from '../../api/account';
import { cents } from '../../api/transfers';
import { nileDepositUSDTContract } from '../../api/tron-assets';
import { atomicAmount } from '../../app/native/chain-transfer/api';

const prefix = '/v1/user/merchant-checkout/preview-combined-nile-';

export async function previewCombinedNile(body: MerchantCombinedNilePreviewRequest, token: boolean, total: string, signal: AbortSignal) {
  const options = { method: 'POST' as const, body, signal, timeoutMs: 30_000 };
  const data = token
    ? await userRequest(prefix + 'usdt', decodeData<MerchantCombinedNileUsdtPreviewData>, options)
    : await userRequest(prefix + 'trx', decodeData<MerchantCombinedNileTrxPreviewData>, options);
  const q = data.chain;
  const amount = cents(total), balance = cents(data.balanceUsd), chain = cents(q.amountUsd);
  if (data.amountUsd !== total || !balance || !chain || balance !== cents(body.balanceUsd) ||
      balance + chain !== amount || typeof data.insufficientUsd !== 'boolean' ||
      !Number.isSafeInteger(q.referenceBlock) || q.referenceBlock <= 0) throw new Error('Invalid Nile split');

  // Both Nile assets have six decimal places. Round the USD shortfall up
  // once, without converting either the rate or the amount to a JS number.
  const usdt = 'principalUsdt' in q;
  const usdCentsInRateUnits = chain * 10n ** (18n - 2n);
  const trxRate = atomicAmount(q.usdPerTrx, 18);
  const rate = usdt ? atomicAmount(q.usdPerUsdt, 18) : trxRate;
  const atoms = atomicAmount(usdt ? q.principalUsdt : q.principalTrx, 6);
  const burn = atomicAmount(q.estimatedBurnTrx, 6), full = atomicAmount(q.burnWithoutBandwidthTrx, 6);
  if (usdt !== token || !trxRate || !rate || !atoms || atoms !== (usdCentsInRateUnits * 1_000_000n + rate - 1n) / rate ||
      burn === undefined || full === undefined) throw new Error('Invalid Nile principal or network cost');
  if (usdt) {
    const energy = atomicAmount(q.energyBurnTrx, 6), bandwidth = atomicAmount(q.bandwidthBurnTrx, 6);
    if (q.contract !== nileDepositUSDTContract || typeof q.insufficientTrx !== 'boolean' || !atomicAmount(q.energyLimitTrx, 6) ||
        energy === undefined || bandwidth === undefined || bandwidth > full || energy + bandwidth !== burn) {
      throw new Error('Invalid Nile USDT fee estimate');
    }
  } else if (typeof q.insufficientBalance !== 'boolean' || burn > full || atomicAmount(q.estimatedTotalTrx, 6) !== atoms + burn) {
    throw new Error('Invalid Nile TRX spend');
  }
  return { ...q, split: { balanceUsd: data.balanceUsd, insufficientUsd: data.insufficientUsd } };
}
