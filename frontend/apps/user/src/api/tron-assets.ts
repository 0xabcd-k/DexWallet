import type { ChainAsset } from '@dexwallet/api-contract/platform';

export const nileDepositTRX = 'tron-nile:trx';
export const nileDepositUSDTContract = 'TYGk3YPGFa7ZLhXfDBd5QzN9Ms9DmPC9tn';
export const nileDepositUSDT = 'tron-nile:usdt:' + nileDepositUSDTContract;
export const nileDepositEnergyLimitSun = 15_000_000;

export function isNileDepositTRX(asset: ChainAsset) {
  return asset.id === nileDepositTRX && asset.symbol === 'TRX' && asset.decimals === 6 && asset.origin === 'native' && asset.contract === '';
}

export function isNileDepositUSDT(asset: ChainAsset) {
  return asset.id === nileDepositUSDT && asset.contract === nileDepositUSDTContract && asset.symbol === 'USDT' && asset.decimals === 6 && asset.origin === 'test_fixture';
}
