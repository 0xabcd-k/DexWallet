import { solanaAssetSymbol, solanaDepositSOL as sol, solanaTestUSDTPrefix } from './solana-assets';
import { baseDepositETH, baseDepositUSDC } from '../app/native/chain-transfer/base-deposit-asset';
import { nileDepositTRX, nileDepositUSDT, nileDepositUSDTContract } from './tron-assets';
import { nativeTonAsset, testJettonAsset, testJettonMaster } from '../app/native/chain-transfer/ton-deposit-asset';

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
