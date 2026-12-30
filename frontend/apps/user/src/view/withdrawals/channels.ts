import type { ChainAsset, WithdrawalChannelData } from '@dexwallet/api-contract/platform';
import { nativeTonAsset, testJettonAsset } from '../../app/native/chain-transfer/ton-deposit-asset';
import { withdrawalBaseETH, withdrawalBaseUSDC, withdrawalNileTRX, withdrawalNileUSDT, withdrawalSOL, withdrawalUSDC } from '../../api/withdrawals';

export type WithdrawalAsset = Pick<ChainAsset, 'id' | 'symbol' | 'origin'> & { payable: boolean };
export type WithdrawalNetwork = {
  id: string; account: 'solana' | 'base' | 'tron' | 'ton-testnet'; assets: WithdrawalAsset[];
};

// The withdrawal channel is independent of the wallet holdings and deposit catalogs.
export function withdrawalNetworks(channel?: WithdrawalChannelData) {
  const networks: WithdrawalNetwork[] = [];
  if (!channel) return networks;
  function network(id: string, account: WithdrawalNetwork['account']) {
    const assets: WithdrawalAsset[] = [];
    return (assetId: string, symbol: string, origin: ChainAsset['origin'], payable: boolean | undefined, preview = payable) => {
      if (!preview) return;
      if (!assets.length) networks.push({ id, account, assets });
      assets.push({ id: assetId, symbol, origin, payable: !!payable });
    };
  }
  const solana = network('solana-devnet', 'solana');
  solana(withdrawalSOL, 'SOL', 'native', channel.available);
  solana(withdrawalUSDC, 'USDC', 'issuer', channel.available && channel.usdcEnabled);
  if (channel.testUsdtAssetId) solana(channel.testUsdtAssetId, 'USDT', 'test_fixture', channel.available);

  const base = network('base-sepolia', 'base');
  base(withdrawalBaseETH, 'ETH', 'native', channel.baseEthEnabled, channel.baseEthPreviewEnabled);
  base(withdrawalBaseUSDC, 'USDC', 'issuer', channel.baseUsdcEnabled, channel.baseUsdcPreviewEnabled);

  const nile = network('tron-nile', 'tron');
  nile(withdrawalNileTRX, 'TRX', 'native', channel.nileTrxEnabled, channel.nileTrxPreviewEnabled);
  nile(withdrawalNileUSDT, 'USDT', 'test_fixture', channel.nileUsdtEnabled);

  const ton = network('ton-testnet', 'ton-testnet');
  ton(nativeTonAsset, 'TON', 'native', channel.tonEnabled, channel.tonPreviewEnabled);
  ton(testJettonAsset, 'USDT', 'test_fixture', channel.tonUsdtEnabled, channel.tonUsdtPreviewEnabled);
  return networks;
}

export function withdrawalChoice(networks: WithdrawalNetwork[], id: string) {
  const choices = networks.flatMap(network => network.assets.map(asset => ({ network, asset })));
  return id ? choices.find(c => c.asset.id === id) : choices.find(c => c.asset.payable) ?? choices[0];
}
