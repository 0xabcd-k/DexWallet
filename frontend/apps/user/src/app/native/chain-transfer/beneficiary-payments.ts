import { decodeData } from '@dexwallet/api-client';
import type { BeneficiaryPaymentsData } from '@dexwallet/api-contract/platform';
import { userRequest } from '../../../api/account';
import { atomicAmount } from './api';
import { beneficiaryAssetSymbol, solanaDepositSOL as sol } from './sol-deposit-asset';
import { baseDepositETH, baseDepositUSDC } from './base-deposit-asset';

export type BeneficiaryNetwork = 'solana' | 'base';

export function paymentAsset(network: BeneficiaryNetwork, assetId?: string) {
  if (network === 'base') {
    if (assetId === baseDepositETH) return { symbol: 'ETH', decimals: 18 };
    if (assetId === baseDepositUSDC) return { symbol: 'USDC', decimals: 6 };
    return;
  }
  const symbol = beneficiaryAssetSymbol(assetId === undefined ? sol : assetId);
  if (symbol) return { symbol, decimals: symbol === 'SOL' ? 9 : 6 };
}

export function getBeneficiaryPayments(network: BeneficiaryNetwork, before: string, signal: AbortSignal) {
  const solana = network === 'solana';
  const params = new URLSearchParams(solana ? { includeTokens: 'true', includeFixtures: 'true' } : { includeNative: 'true' });
  if (before) params.set('before', before);
  const path = solana ? '/v1/user/sol-beneficiary-payments' : '/v1/user/base-beneficiary-payments';
  return userRequest(path + (params.size ? '?' + params : ''), value => {
    const page = decodeData<BeneficiaryPaymentsData>(value);
    if (!Array.isArray(page.items) || page.items.some(p => {
      const asset = p && paymentAsset(network, p.assetId);
      return !asset || !/^[0-9a-f]{32}$/.test(p.quoteIdx) || !/^0\d{16,19}$/.test(p.beneficiaryIdx) ||
        (atomicAmount(p.payQuantity, asset.decimals) ?? 0n) <= 0n || (atomicAmount(p.targetUsd, 2) ?? 0n) <= 0n ||
        !Number.isSafeInteger(p.acceptedAt) || p.acceptedAt <= 0;
    }) || (page.nextCursor !== undefined && page.nextCursor !== page.items.at(-1)?.quoteIdx)) throw new TypeError('Invalid beneficiary payment history');
    // Earlier servers only returned SOL and omitted the asset ID.
    return { ...page, items: page.items.map(p => ({ ...p, assetId: p.assetId ?? sol })) };
  }, { signal });
}
