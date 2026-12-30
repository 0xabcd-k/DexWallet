import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { MemoryRouter } from 'react-router';
import { describe, expect, it, vi } from 'vitest';
import { createAppI18n, I18nextProvider } from '@dexwallet/i18n';
import type { ChainNetwork, ChainAssetBalance } from '../../packages/api-contract/src/platform';
import { appResources } from '../../apps/user/src/locales';
import { AssetBrowser } from '../../apps/user/src/view/chain-assets';
import { decodeCatalog, decodeQuantities } from '../../apps/user/src/app/native/chain-assets/api';
import { addressFor, favoritesStore, type ViewingWallet } from '../../apps/user/src/app/native/chain-assets/wallets';
import { boundaries } from './local-wallet-fixture';

const base: ChainNetwork = { id: 'base-mainnet', family: 'base', testnet: false, enabled: true, assets: [
  { id: 'base-mainnet:eth', symbol: 'ETH', contract: '', decimals: 18, origin: 'native' },
  { id: 'base-mainnet:usdc', symbol: 'USDC', contract: '0x833589fCD6eDb6E08f4c7C32D4f71b54bdA02913', decimals: 6, origin: 'issuer' },
] };
const testnet: ChainNetwork = { ...base, id: 'base-sepolia', testnet: true, assets: base.assets.map(a => ({ ...a, id: a.id.replace('mainnet','sepolia') })) };
const wallets: ViewingWallet[] = [
  { id: 'a', name: 'Primary', source: 'local', accounts: [{ network: 'base', address: '0x0000000000000000000000000000000000000001' }] },
  { id: 'b', name: 'Second', source: 'local', accounts: [{ network: 'base', address: '0x0000000000000000000000000000000000000002' }] },
];
function balances(network: ChainNetwork, quantity = '0'): ChainAssetBalance[] { return network.assets.map(a => ({ assetId: a.id, quantity, status: 'ok', errorCode: 'NONE', queriedAt: 1794800000000 })); }
type Reader = (n: ChainNetwork, address: string, signal: AbortSignal) => Promise<ChainAssetBalance[]>;
async function setup(quantities: Reader = vi.fn(async (n: ChainNetwork) => balances(n)), stars: string[] = []) {
  const f = boundaries(), favorites = favoritesStore('user-a', f.catalog);
  await favorites.write(stars);
  const i18n = await createAppI18n('user', appResources, 'en');
  const catalog = vi.fn(async () => [base, testnet]);
  render(<I18nextProvider i18n={i18n}><MemoryRouter><AssetBrowser wallet={wallets[0]!} favorites={favorites} quantities={quantities} catalog={catalog}/></MemoryRouter></I18nextProvider>);
  await screen.findByRole('button', { name: 'Chain Base Mainnet' });
  return { ...f, quantities, favorites };
}
async function choose(button: RegExp, label: string) {
  fireEvent.click(screen.getByRole('button', { name: button }));
  const sheet = await screen.findByRole('dialog');
  fireEvent.click(within(sheet).getByRole('button', { name: label }));
}
describe('read-only asset boundary', () => {
  it('keeps exact decimal strings and rejects wrong address, precision and zero-on-error', () => {
    expect(decodeCatalog({ data: { networks: [base, testnet] } })).toEqual([base, testnet]);
    const address = wallets[0]!.accounts[0]!.address, decode = decodeQuantities(base, address);
    const payload = { data: { network: base.id, address, items: balances(base) } };
    payload.data.items[0]!.quantity = '9007199254740993.000000000000000001';
    expect(decode(payload)[0]!.quantity).toBe(payload.data.items[0]!.quantity);
    const optionalPrice = { ...payload.data.items[0], referenceUsd: 'invalid' };
    const withoutPrice = decode({ data: { ...payload.data, items: [optionalPrice, payload.data.items[1]] } });
    expect(withoutPrice[0]?.quantity).toBe(payload.data.items[0]!.quantity);
    expect(withoutPrice[0]?.referenceUsd).toBeUndefined();
    expect(() => decode({ data: { ...payload.data, address: wallets[1]!.accounts[0]!.address } })).toThrow();
    payload.data.items[1]!.quantity = '1.0000001'; expect(() => decode(payload)).toThrow();
    payload.data.items[1] = { ...payload.data.items[1]!, quantity: '0', status: 'unavailable', errorCode: 'UPSTREAM_INVALID' }; expect(() => decode(payload)).toThrow();
    payload.data.items[1]!.quantity = ''; expect(decode(payload)[1]!.quantity).toBe('');
    payload.data.items[1]!.assetId = 'base-mainnet:other-token'; expect(() => decode(payload)).toThrow();
    expect(() => decodeCatalog({ data: { networks: [{ ...base, assets: [{ ...base.assets[1], origin: 'test_fixture' }] }] } })).toThrow();
  });
  it('isolates favorites between product users and TON networks', async () => {
    const f = boundaries(), a = favoritesStore('a', f.catalog), b = favoritesStore('b', f.catalog);
    const ids = ['base-mainnet:usdc', 'ton-testnet:usdt:kQD0GKBM8ZbryVk2aESmzfU6b9b_8era_IkvBSELujFZPsyy'];
    await a.write(ids); expect(await b.read()).toEqual([]); expect(await a.read()).toEqual(ids);
    const wallet: ViewingWallet = { id: 'external', name: 'TON', source: 'external', accounts: [{ network: 'ton-testnet', address: 'test-address' }] };
    expect(addressFor(wallet, { ...base, id: 'ton-mainnet', family: 'ton' })).toBeUndefined();
    expect(addressFor(wallet, { ...base, id: 'ton-testnet', family: 'ton', testnet: true })).toBe('test-address');
  });
});
describe('asset query and favorites', () => {
  it('shows one selected coin, separates identical symbols across networks and saves only after a successful write', async () => {
    const f = await setup(async n => balances(n, n.testnet ? '3' : '0').map(b => ({ ...b, referenceUsd: n.testnet ? '2.94' : '0' })));
    expect(await screen.findByText('≈ $0.00')).toBeInTheDocument();
    expect(screen.getByText('Favorite an asset to see it here.')).toBeInTheDocument();
    expect(screen.queryByRole('combobox')).toBeNull();
    expect(screen.queryByRole('textbox')).toBeNull();
    expect(screen.queryByRole('link')).toBeNull();
    await choose(/^Asset /, 'USDC');
    fireEvent.click(screen.getByRole('button', { name: 'Favorite' }));
    await screen.findByRole('button', { name: 'Favorited' });
    expect(await f.favorites.read()).toEqual(['base-mainnet:usdc']);
    await choose(/^Chain /, 'Base Sepolia');
    expect(screen.getByRole('button', { name: 'Asset ETH' })).toBeInTheDocument();
    await choose(/^Asset /, 'USDC');
    fireEvent.click(screen.getByRole('button', { name: 'Favorite' }));
    await waitFor(() => expect(screen.getAllByRole('listitem')).toHaveLength(2));
    expect(await f.favorites.read()).toEqual(['base-mainnet:usdc', 'base-sepolia:usdc']);
    expect(screen.getAllByText('≈ $2.94')).toHaveLength(2);
    const list = within(screen.getByRole('list'));
    expect(list.getByText('0')).toBeInTheDocument();
    expect(list.getByText('3')).toBeInTheDocument();
    expect(list.queryByRole('button')).toBeNull();
    f.control.failCatalog = true;
    fireEvent.click(screen.getByRole('button', { name: 'Favorited' }));
    await screen.findByRole('alert');
    expect(list.getAllByRole('listitem')).toHaveLength(2);
    f.control.failCatalog = false;
    fireEvent.click(screen.getByRole('button', { name: 'Favorited' }));
    await waitFor(() => expect(list.getAllByRole('listitem')).toHaveLength(1));
    expect(await f.favorites.read()).toEqual(['base-mainnet:usdc']);
  });

  it('batches favorite networks, shares current results and preserves other coins when refreshing fails', async () => {
    let offline = false;
    const read = vi.fn(async (n: ChainNetwork) => {
      if (offline) throw new Error('offline');
      return balances(n, n.testnet ? '8' : '0').map((b, i) => i === 0 ? { ...b, referenceUsd: '0' } : { ...b, quantity: '2.01' });
    });
    await setup(read, ['base-mainnet:eth', 'base-mainnet:usdc', 'base-sepolia:usdc']);
    await waitFor(() => expect(screen.getAllByText('≈ $0.00')).toHaveLength(2));
    expect(read).toHaveBeenCalledTimes(2);
    expect(screen.getAllByText('USD estimate unavailable')).toHaveLength(2);
    offline = true;
    fireEvent.click(screen.getByRole('button', { name: 'Refresh' }));
    await screen.findByRole('alert');
    expect(screen.getAllByText('—')).toHaveLength(2);
    expect(screen.queryByText('0')).toBeNull();
    expect(screen.getAllByText('2.01')).toHaveLength(2);
    offline = false;
    fireEvent.click(screen.getByRole('button', { name: 'Try again' }));
    await waitFor(() => expect(screen.getAllByText('≈ $0.00')).toHaveLength(2));
  });

  it('clears the current result, ignores late responses across coin and chain switches and never rounds small holdings to zero', async () => {
    const pending: { signal: AbortSignal; resolve: (items: ChainAssetBalance[]) => void }[] = [];
    await setup((_network, _address, signal) => new Promise(resolve => pending.push({ signal, resolve })));
    await act(async () => pending[0]!.resolve(balances(base, '22')));
    expect(screen.getByText('22')).toBeInTheDocument();
    await choose(/^Asset /, 'USDC');
    expect(screen.queryByText('22')).toBeNull();
    await choose(/^Asset /, 'ETH');
    expect(pending[1]?.signal.aborted).toBe(true);
    await choose(/^Chain /, 'Base Sepolia');
    expect(pending[2]?.signal.aborted).toBe(true);
    expect(screen.getByRole('status')).toHaveTextContent('Reading on-chain quantities');
    await act(async () => pending[3]!.resolve(balances(testnet, '0.000000000000000001').map(b => ({ ...b, referenceUsd: '0.000000000000002' }))));
    await act(async () => { pending[1]!.resolve(balances(base, '77')); pending[2]!.resolve(balances(base, '99')); });
    expect(screen.getByText('< $0.01')).toBeInTheDocument();
    expect(screen.getByText('0.000000000000000001')).toBeInTheDocument();
    expect(screen.queryByText('99')).toBeNull();
  });

  it('keeps a single failed holding separate from a zero balance on the same network', async () => {
    await setup(async n => [balances(n)[0]!, { ...balances(n)[1]!, quantity: '', status: 'unavailable', errorCode: 'UPSTREAM_UNAVAILABLE' }], ['base-mainnet:eth','base-mainnet:usdc']);
    await choose(/^Asset /, 'USDC');
    await screen.findByRole('alert');
    expect(screen.getAllByText('Could not load balance')).toHaveLength(2);
    expect(screen.getAllByText('0')).toHaveLength(1);
    expect(screen.getByText('USD estimate unavailable')).toBeInTheDocument();
  });
});
