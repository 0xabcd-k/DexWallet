import { atomicAmount } from './api';
import type { ChainAsset, DepositQuoteData } from '@dexwallet/api-contract/platform';

export const baseDepositUSDC = 'base-sepolia:usdc';
export const baseDepositETH = 'base-sepolia:eth';
export const baseUSDCContract = '0x036CbD53842c5426634e7929541eC2318f3dCF7e';

export function isBaseDepositETH(asset: ChainAsset) {
  return asset.id === baseDepositETH && asset.origin === 'native' && asset.symbol === 'ETH' &&
    asset.decimals === 18 && asset.contract === '';
}

export function isBaseDepositUSDC(asset: ChainAsset) {
  return asset.id === baseDepositUSDC && asset.origin === 'issuer' && asset.symbol === 'USDC' &&
    asset.decimals === 6 && asset.contract.toLowerCase() === baseUSDCContract.toLowerCase();
}

export function validBaseDepositReserve(q: DepositQuoteData) {
  if (typeof q.baseFailureFeeCapUsd !== 'string' || !/^(0|[1-9]\d*)\.\d{2}$/.test(q.baseFailureFeeCapUsd) || typeof q.baseGasUsdPerEth !== 'string' ||
      typeof q.estimatedGas !== 'string' || typeof q.gasUsd !== 'string' || q.gasAssetId !== baseDepositETH) return false;
  const fee = atomicAmount(q.estimatedGas, 18), rate = atomicAmount(q.baseGasUsdPerEth, 18);
  if (!fee || !rate || (q.assetId === baseDepositETH && (typeof q.usdPerCoin !== 'string' || atomicAmount(q.usdPerCoin, 18) !== rate))) return false;
  const cost = fee * rate;
  return atomicAmount(q.gasUsd, 36) === cost && atomicAmount(q.baseFailureFeeCapUsd, 2) === cost / (10n ** 34n);
}
