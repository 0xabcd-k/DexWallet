import type { ChainAsset } from '@dexwallet/api-contract/platform';

export const nativeTonAsset = 'ton-testnet:ton';
export function isNativeTon(asset: ChainAsset) {
  return asset.id === nativeTonAsset && asset.symbol === 'TON' && asset.origin === 'native' && asset.decimals === 9 && asset.contract === '';
}

export const testJettonMaster = '0:f418a04cf196ebc959366844a6cdf53a6fd6fff1eadafc892f05210bba31593e';
export const maxTonW5AdvanceNano = 3_000_000n;
export const tonJettonTransferNano = 50_000_000n;
export const testJettonAsset = 'ton-testnet:usdt:' + testJettonMaster;

export function isTestUSDTJetton(asset: ChainAsset) {
  return asset.id === testJettonAsset && asset.contract === testJettonMaster && asset.symbol === 'USDT' &&
    asset.origin === 'test_fixture' && asset.decimals === 6;
}
