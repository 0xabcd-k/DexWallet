import { decodeData } from '@dexwallet/api-client';
import type { BeneficiaryPaymentsData } from '@dexwallet/api-contract/platform';
import { userRequest } from '../../../api/account';
import { atomicAmount } from './api';
import { solanaAssetSymbol, solanaDepositSOL as sol, solanaTestUSDTPrefix } from '../../../api/solana-assets';
import { baseDepositETH, baseDepositUSDC } from './base-deposit-asset';
import { nileDepositTRX, nileDepositUSDT, nileDepositUSDTContract } from '../../../api/tron-assets';
import { nativeTonAsset, testJettonAsset, testJettonMaster } from './ton-deposit-asset';

export type BeneficiaryNetwork = 'solana' | 'base' | 'tron' | 'ton';

type PaymentAsset = { symbol: string; decimals: number; contract?: string };

export function paymentAsset(network: BeneficiaryNetwork, assetId?: string): PaymentAsset | undefined {
  if (network === 'ton') {
    if (assetId === nativeTonAsset) return { symbol: 'TON', decimals: 9 };
    if (assetId === testJettonAsset) return { symbol: 'USDT', decimals: 6, contract: testJettonMaster };
    return;
  }
  if (network === 'tron') {
    if (assetId === nileDepositTRX) return { symbol: 'TRX', decimals: 6 };
    if (assetId === nileDepositUSDT) return { symbol: 'USDT', decimals: 6, contract: nileDepositUSDTContract };
    return;
  }
  if (network === 'base') {
    if (assetId === baseDepositETH) return { symbol: 'ETH', decimals: 18 };
    if (assetId === baseDepositUSDC) return { symbol: 'USDC', decimals: 6 };
    return;
  }
  const symbol = solanaAssetSymbol(assetId === undefined ? sol : assetId);
  if (symbol === 'USDT' && assetId) return { symbol, decimals: 6, contract: assetId.slice(solanaTestUSDTPrefix.length) };
  if (symbol) return { symbol, decimals: symbol === 'SOL' ? 9 : 6 };
}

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
        !Number.isSafeInteger(p.acceptedAt) || p.acceptedAt <= 0;
    }) || (page.nextCursor !== undefined && page.nextCursor !== page.items.at(-1)?.quoteIdx)) throw new TypeError('Invalid beneficiary payment history');
    // Earlier servers only returned SOL and omitted the asset ID.
    return { ...page, items: page.items.map(p => ({ ...p, assetId: p.assetId ?? sol })) };
  }, { signal });
}
