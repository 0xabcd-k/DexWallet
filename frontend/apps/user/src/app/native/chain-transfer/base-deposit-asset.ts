import type { ChainAsset } from '@dexwallet/api-contract/platform';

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
