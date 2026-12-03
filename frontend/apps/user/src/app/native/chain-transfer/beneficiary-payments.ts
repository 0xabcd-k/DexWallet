import { decodeData } from '@dexwallet/api-client';
import type { BeneficiaryPaymentsData } from '@dexwallet/api-contract/platform';
import { userRequest } from '../../../api/account';
import { atomicAmount } from './api';
import { solanaDepositSOL } from '../../../api/solana-assets';
import { paymentAsset, type BeneficiaryNetwork } from '../../../api/deposit-assets';

export function getBeneficiaryPayments(network: BeneficiaryNetwork, before: string, signal: AbortSignal) {
  const params = new URLSearchParams();
  if (network === 'solana') params.set('includeTokens', 'true');
  if (network === 'solana' || network === 'tron' || network === 'ton') params.set('includeFixtures', 'true');
  if (network === 'base') params.set('includeNative', 'true');
  if (before) params.set('before', before);
  const path = '/v1/user/' + (network === 'solana' ? 'sol' : network) + '-beneficiary-payments';
  return userRequest(path + (params.size ? '?' + params : ''), value => {
    const page = decodeData<BeneficiaryPaymentsData>(value);
    if (!Array.isArray(page.items) || page.items.some(p => {
      const asset = p && paymentAsset(network, p.assetId);
      return !asset || !/^[0-9a-f]{32}$/.test(p.quoteIdx) || !/^0\d{16,19}$/.test(p.beneficiaryIdx) ||
        (atomicAmount(p.payQuantity, asset.decimals) ?? 0n) <= 0n || (atomicAmount(p.targetUsd, 2) ?? 0n) <= 0n ||
        (p.grossUsd !== undefined && (typeof p.grossUsd !== 'string' || (atomicAmount(p.grossUsd, 2) ?? 0n) < (atomicAmount(p.targetUsd, 2) ?? 0n))) ||
        !Number.isSafeInteger(p.acceptedAt) || p.acceptedAt <= 0;
    }) || (page.nextCursor !== undefined && page.nextCursor !== page.items.at(-1)?.quoteIdx)) throw new TypeError('Invalid beneficiary payment history');
    // Earlier servers only returned SOL and omitted the asset ID.
    return { ...page, items: page.items.map(p => ({ ...p, assetId: p.assetId ?? solanaDepositSOL })) };
  }, { signal });
}
