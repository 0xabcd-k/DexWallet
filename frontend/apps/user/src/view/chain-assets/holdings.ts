import { useCallback, useEffect, useRef, useState } from 'react';
import type { ChainAsset, ChainAssetBalance, ChainNetwork } from '@dexwallet/api-contract/platform';
import { addressFor, type ViewingWallet } from '../../app/native/chain-assets/wallets';
import type { getQuantities } from '../../app/native/chain-assets/api';

export type Holding = ChainAssetBalance | 'failed' | 'disabled' | 'noAddress' | undefined;
export interface Selection { network: ChainNetwork; asset: ChainAsset }

// One balance call covers the entire network. Keep successful favorites visible
// when a different coin is refreshed, even if its network request fails.
export function useHoldings(wallet: ViewingWallet, networks: ChainNetwork[], initial: string[], quantities: typeof getQuantities) {
  const first = networks.find(n => n.enabled && addressFor(wallet, n)) ?? networks.find(n => addressFor(wallet, n)) ?? networks[0]!;
  const [selected, setSelected] = useState<Selection>({ network: first, asset: first.assets[0]! });
  const [items, setItems] = useState<Record<string, Holding>>({});
  const pending = useRef(new Map<string, AbortController>());

  const read = useCallback((network: ChainNetwork, asset?: ChainAsset) => {
    const address = addressFor(wallet, network);
    if (!address || !network.enabled) return;
    pending.current.get(network.id)?.abort();
    const controller = new AbortController();
    pending.current.set(network.id, controller);
    if (asset) setItems(old => ({ ...old, [asset.id]: undefined }));
    function publish(balances?: ChainAssetBalance[]) {
      if (controller.signal.aborted) return;
      pending.current.delete(network.id);
      setItems(old => {
        const next = { ...old };
        for (const coin of network.assets) {
          if (asset && coin !== asset && old[coin.id] !== undefined) continue;
          next[coin.id] = balances?.find(b => b.assetId === coin.id) ?? 'failed';
        }
        return next;
      });
    }
    void quantities(network, address, controller.signal).then(publish, () => publish());
  }, [wallet, quantities]);

  useEffect(() => {
    const requests = pending.current;
    read(first);
    for (const n of networks) {
      if (n !== first && n.assets.some(a => initial.includes(a.id))) read(n);
    }
    return () => {
      for (const request of requests.values()) request.abort();
      requests.clear();
    };
  }, [first, networks, initial, read]);

  function holding({ network, asset }: Selection): Holding {
    if (!addressFor(wallet, network)) return 'noAddress';
    return network.enabled ? items[asset.id] : 'disabled';
  }
  function select(next: Selection, keepPrevious: boolean) {
    const previous = selected.network;
    if (previous !== next.network && !keepPrevious) {
      pending.current.get(previous.id)?.abort();
      pending.current.delete(previous.id);
    }
    setSelected(next);
    read(next.network, next.asset);
  }
  return { selected, select, holding, refresh: () => read(selected.network, selected.asset) };
}
