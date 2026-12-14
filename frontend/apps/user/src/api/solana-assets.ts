import type { ChainAsset } from '@dexwallet/api-contract/platform';
import { base58 } from '@scure/base';

export const solanaDepositSOL = 'solana-devnet:sol';
export const solanaDepositUSDC = 'solana-devnet:usdc';
export const solanaTestUSDTPrefix = 'solana-devnet:usdt:';
export const solanaDevnetUSDCMint = '4zMMC9srt5Ri5X14GAgXhaHii3GnPAEERYPJgZJDncDU';

export function isSolanaBeneficiaryAsset(asset: ChainAsset) {
  return asset.id === solanaDepositSOL && asset.symbol === 'SOL' && asset.origin === 'native' && asset.decimals === 9 && asset.contract === '' ||
    asset.id === solanaDepositUSDC && asset.symbol === 'USDC' && asset.origin === 'issuer' && asset.decimals === 6 && asset.contract === solanaDevnetUSDCMint ||
    asset.origin === 'test_fixture' && asset.symbol === 'USDT' && asset.decimals === 6 &&
      asset.id === solanaTestUSDTPrefix + asset.contract && !!depositTokenMint(asset.id);
}

export function isMerchantTestUsdt(id?: string): id is `${typeof solanaTestUSDTPrefix}${string}` {
  return !!id && id.startsWith(solanaTestUSDTPrefix) && !!depositTokenMint(id);
}

export function solanaAssetSymbol(assetId?: string) {
  if (assetId === solanaDepositSOL) return 'SOL';
  if (assetId === solanaDepositUSDC) return 'USDC';
  if (assetId && depositTokenMint(assetId)) return 'USDT';
}

export function depositTokenMint(assetId: string): Uint8Array | undefined {
  if (assetId === solanaDepositUSDC) return base58.decode(solanaDevnetUSDCMint);
  if (typeof assetId !== 'string' || !assetId.startsWith(solanaTestUSDTPrefix)) return;
  const address = assetId.slice(solanaTestUSDTPrefix.length);
  if (!/^[1-9A-HJ-NP-Za-km-z]{32,44}$/.test(address) || address === solanaDevnetUSDCMint) return;
  const mint = base58.decode(address);
  if (mint.length === 32 && mint.some(byte => byte !== 0)) return mint;
}
