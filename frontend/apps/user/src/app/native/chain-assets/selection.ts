import type { ChainNetwork } from '@dexwallet/api-contract/platform';
import { addressFor, type ViewingWallet } from './wallets';

export type AssetSelection = { wallet: string; network: string; asset: string };

export function assetSelection(params: URLSearchParams, page: 'receive' | 'transfer'): AssetSelection | null | undefined {
  const keys = ['wallet', 'network', 'asset'] as const;
  const fields = [...params.keys()];
  if (!keys.some(key => params.has(key))) {
    if (page === 'transfer' && (fields.some(key => key !== 'request') || fields.length > 1)) return null;
    return undefined;
  }
  if (page === 'receive' ? fields.length !== 4 || params.get('tab') !== 'chain' : fields.length !== 3) return null;
  if (!keys.every(key => params.getAll(key).length === 1 && params.get(key))) return null;
  return { wallet: params.get('wallet')!, network: params.get('network')!, asset: params.get('asset')! };
}

export function selectionAvailable(selection: AssetSelection, wallets: ViewingWallet[], networks: ChainNetwork[]) {
  const wallet = wallets.find(w => w.id === selection.wallet);
  const network = networks.find(n => n.id === selection.network);
  return !!(wallet && network && addressFor(wallet, network) && network.assets.some(a => a.id === selection.asset));
}

export function assetRoute(path: '/receive' | '/chain-transfer' | '/chain-assets', selection: AssetSelection) {
  const params = new URLSearchParams(selection);
  if (path === '/receive') params.set('tab', 'chain');
  return path + '?' + params.toString();
}
