import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { MemoryRouter } from 'react-router';
import { createAppI18n, I18nextProvider } from '@dexwallet/i18n';
import type { ReactNode } from 'react';
import type { ChainNetwork, ChainTargetData, ChainTransferPreviewData } from '../../packages/api-contract/src/platform';
import { appResources } from '../../apps/user/src/locales';
import { receiveFields, isChainInput, chainPreparationRoute } from '../../apps/user/src/app/chain-intent';
import { installNativeLifecycle, nativeDestination } from '../../apps/user/src/app/native/lifecycle';
import * as assets from '../../apps/user/src/app/native/chain-assets/api';
import { decodePreview } from '../../apps/user/src/app/native/chain-transfer/api';
import { assetRoute, assetSelection, selectionAvailable } from '../../apps/user/src/app/native/chain-assets/selection';
import { AssetActionBoundary } from '../../apps/user/src/view/chain-transfer/sources';
import { ChainReceiveForm } from '../../apps/user/src/view/chain-transfer/receive';
import { PreparationForm } from '../../apps/user/src/view/chain-transfer';
import type { ViewingWallet } from '../../apps/user/src/app/native/chain-assets/wallets';

const network: ChainNetwork = { id: 'base-sepolia', family: 'base', testnet: true, enabled: false, assets: [
  { id: 'base-sepolia:eth', symbol: 'ETH', contract: '', decimals: 18, origin: 'native' },
  { id: 'base-sepolia:usdc', symbol: 'USDC', contract: '0x036CbD53842c5426634e7929541eC2318f3dCF7e', decimals: 6, origin: 'issuer' },
] };
const networks = [network], address = '0x0000000000000000000000000000000000000001';
const wallets: ViewingWallet[] = [
  { id: 'local', name: 'Primary', source: 'local', accounts: [{ network: 'base', address }] },
  { id: 'external', name: 'TON external', source: 'external', accounts: [{ network: 'ton-testnet', address: 'other-network' }] },
];
function target(assetId = network.assets[0]!.id): ChainTargetData {
  return { network: network.id, assetId, address, receiveCode: `com.dexwallet.app://chain-transfer?address=${address}&asset=${encodeURIComponent(assetId)}&network=base-sepolia&v=1` };
}
const result = (amount = '1.000000000000000001'): ChainTransferPreviewData => ({ target: target(), amount, canSubmit: false, blockReason: 'CHANNEL_NOT_OPEN' });
async function setup(node: ReactNode) {
  const i18n = await createAppI18n('user', appResources, 'en');
  return render(<I18nextProvider i18n={i18n}><MemoryRouter>{node}</MemoryRouter></I18nextProvider>);
}
describe('chain target trust boundary', () => {
  it('waits for cold-start lazy navigation before the initial screen can redirect', async () => {
    const nativeApp = { addListener: vi.fn(async () => ({ remove: async () => {} })), getLaunchUrl: async () => ({ url: target().receiveCode }) } as unknown as Parameters<typeof installNativeLifecycle>[1];
    let finish!: () => void;
    const navigate = vi.fn(() => new Promise<void>(r => { finish = r; }));
    const router = { navigate } as unknown as Parameters<typeof installNativeLifecycle>[0];
    let completed = false;
    const installation = installNativeLifecycle(router, nativeApp).then(() => { completed = true; });
    await waitFor(() => expect(navigate).toHaveBeenCalledWith(chainPreparationRoute(target().receiveCode)));
    expect(completed).toBe(false); finish(); await installation; expect(completed).toBe(true);
  });
  it('only routes a versioned destination, rejecting amount, memo, call data and ambiguous links', () => {
    const code = target().receiveCode;
    expect(receiveFields(code)).toEqual({ network: network.id, assetId: network.assets[0]!.id, address });
    expect(nativeDestination(code)).toBe(chainPreparationRoute(code));
    for (const value of [code + '&amount=1', code + '&memo=order', code + '&data=0x00', code + '&v=1', code + '#', code.replace('v=1', 'v=2'), code.replace('chain-transfer?', 'evil@chain-transfer?'), code.replace('base-sepolia%3Aeth', 'base-mainnet%3Aeth'), code.replace('com.dexwallet.app:', 'https:')]) {
      expect(receiveFields(value)).toBeUndefined(); expect(nativeDestination(value)).toBeUndefined();
    }
    expect(isChainInput(address)).toBe(true); expect(receiveFields(address)).toBeUndefined();
    expect(isChainInput('09876543210987654')).toBe(false);
  });
  it('requires the exact target and integer amount and never trusts permission to send', () => {
    const input = { network: network.id, assetId: network.assets[0]!.id, address, amount: '1.000000000000000001' };
    expect(decodePreview({ data: result() }, networks, input)).toEqual(result());
    for (const changed of [{ ...result(), amount: '1' }, { ...result(), canSubmit: true }, { ...result(), blockReason: '' }, { ...result(), target: { ...target(), address: address.replace(/1$/, '2') } }, { ...result(), target: target(network.assets[1]!.id) }]) expect(() => decodePreview({ data: changed }, networks, input)).toThrow();
  });
});
describe('chain receive and review', () => {
  it('clears a previous QR immediately and ignores late results after switching assets', async () => {
    const deferred: { id: string; resolve: (value: ChainTargetData) => void; signal: AbortSignal }[] = [];
    const resolve = vi.fn((input: { assetId?: string }, _networks: ChainNetwork[], signal: AbortSignal) => new Promise<ChainTargetData>(done => deferred.push({ id: input.assetId!, resolve: done, signal })));
    const makeQR = vi.fn(async () => 'data:image/png;base64,fixture');
    await setup(<ChainReceiveForm networks={networks} wallets={wallets} tabs={<p>Receive tabs</p>} resolve={resolve} makeQR={makeQR}/>);
    await waitFor(() => expect(deferred).toHaveLength(1));
    await act(async () => deferred[0]!.resolve(target()));
    expect(screen.getByRole('img').getAttribute('alt')).toContain(address);
    expect(screen.queryByRole('combobox')).toBeNull();
    expect(screen.queryByLabelText(/Amount to send/)).toBeNull();
    async function changeToken(from: string, to: string) {
      fireEvent.click(screen.getByRole('button', { name: 'Asset ' + from }));
      fireEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: to }));
    }
    await changeToken('ETH', 'USDC');
    expect(screen.queryByRole('img')).toBeNull();
    expect(screen.queryByText(address)).toBeNull();
    expect(screen.getByRole('button', { name: 'Share' })).toBeDisabled();
    await waitFor(() => expect(deferred).toHaveLength(2)); expect(deferred[0]!.signal.aborted).toBe(true);
    await changeToken('USDC', 'ETH');
    await waitFor(() => expect(deferred).toHaveLength(3));
    await act(async () => deferred[1]!.resolve(target(network.assets[1]!.id)));
    expect(screen.queryByRole('img')).toBeNull();
    expect(screen.queryByText(address)).toBeNull();
    await act(async () => deferred[2]!.resolve(target()));
    expect(screen.getByText(address)).toBeVisible();
    expect(screen.getByRole('img').getAttribute('alt')).toContain('ETH');
    expect(screen.getByRole('button', { name: 'Copy address' })).toBeEnabled();
  });
  it('keeps a failed QR unavailable and allows retry without keeping a stale address', async () => {
    const resolve = vi.fn(async () => target()).mockRejectedValueOnce(new Error('offline'));
    await setup(<ChainReceiveForm networks={networks} wallets={wallets} tabs={null} resolve={resolve} makeQR={async () => 'data:image/png;base64,fixture'}/>);
    await screen.findByRole('alert'); expect(screen.queryByRole('img')).toBeNull();
    expect(screen.queryByRole('status')).toBeNull(); fireEvent.click(screen.getByRole('button', { name: 'Try again' }));
    await screen.findByRole('img');
  });
  it('requires explicit network and asset for a bare address, filters wallets and keeps send disabled', async () => {
    const preview = vi.fn(async () => result());
    await setup(<PreparationForm request={address} networks={networks} wallets={wallets} preview={preview}/>);
    expect(screen.getByRole('button', { name: 'Choose an asset' })).toBeDisabled();
    expect(screen.getByRole('button', { name: 'Continue' })).toBeDisabled();
    fireEvent.click(screen.getByRole('button', { name: 'Choose a network' }));
    fireEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Base Sepolia' }));
    fireEvent.click(screen.getByRole('button', { name: 'Choose an asset' }));
    fireEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'ETH' }));
    fireEvent.change(screen.getByLabelText('Amount to send (ETH)'), { target: { value: result().amount } });
    fireEvent.click(screen.getByRole('button', { name: 'Continue' }));
    fireEvent.click(await screen.findByRole('button', { name: 'Choose payment wallet' }));
    expect(screen.getByRole('button', { name: 'Use selected wallet' })).toBeDisabled();
    fireEvent.click(screen.getByRole('button', { name: 'Primary · Built-in' }));
    expect(screen.queryByRole('button', { name: 'Confirm payment' })).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Use built-in wallet' }));
    expect(screen.queryByRole('button', { name: /TON external/ })).toBeNull();
    expect(screen.getByRole('button', { name: 'Confirm payment' })).toBeDisabled();
    expect(screen.queryByText(/Available balance/)).toBeNull();
    expect(screen.getByText('The USD estimate excludes fees. Network fee and total cost are unavailable.')).toBeInTheDocument();
    expect(preview).toHaveBeenCalledOnce();
  });
  it('checks funds only after applying the selected wallet, distinguishes failed queries and refreshes without sending', async () => {
    const live = { ...network, enabled: true };
    const usdc = live.assets[1]!;
    const preview = vi.fn(async () => ({ ...result('1.25'), target: target(usdc.id) }));
    const balances = vi.spyOn(assets, 'getQuantities').mockResolvedValue([
      { assetId: usdc.id, quantity: '1.249999', status: 'ok', errorCode: 'NONE', queriedAt: Date.now() },
      { assetId: live.assets[0]!.id, quantity: '', status: 'unavailable', errorCode: 'UPSTREAM_UNAVAILABLE', queriedAt: Date.now() },
    ]);
    await setup(<PreparationForm request={address} networks={[live]} wallets={wallets} preview={preview}
      initial={{ wallet: 'local', network: network.id, asset: usdc.id }}/>);
    fireEvent.change(screen.getByLabelText('Amount to send (USDC)'), { target: { value: '1.25' } });
    fireEvent.click(screen.getByRole('button', { name: 'Continue' }));
    fireEvent.click(await screen.findByRole('button', { name: 'Choose payment wallet' }));
    expect(balances).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole('button', { name: 'Use built-in wallet' }));
    expect(await screen.findByText('1.249999 USDC')).toHaveTextContent('Insufficient balance');
    expect(screen.getByText('Balance unavailable')).toBeVisible();
    expect(balances).toHaveBeenCalledWith(live, address, expect.any(AbortSignal));
    fireEvent.click(screen.getByRole('button', { name: 'Recheck amount and fees' }));
    await waitFor(() => expect(balances).toHaveBeenCalledTimes(2));
    expect(preview).toHaveBeenCalledTimes(2);
    expect(screen.getByRole('button', { name: 'Confirm payment' })).toBeDisabled();
    fireEvent.click(screen.getByRole('button', { name: 'Change wallet' }));
    fireEvent.click(screen.getByRole('button', { name: 'Back' }));
    expect(await screen.findByText('Primary · Built-in')).toBeVisible();
    fireEvent.click(screen.getByRole('button', { name: 'Back' }));
    expect(screen.getByLabelText('Amount to send (USDC)')).toHaveValue('1.25');
    expect(screen.getByLabelText('Recipient address')).toHaveValue(address);
  });
  it('values the entered quantity at the current unit price and never uses wallet holdings', async () => {
    const referenceValidUntil = new Date(Date.now() + 60000).toISOString();
    const priced = { ...network, assets: [{ ...network.assets[0]!, referenceUnitUsd: '2000.01', referenceValidUntil }] };
    await setup(<PreparationForm request="" initial={{ wallet: 'local', network: network.id, asset: priced.assets[0]!.id }} networks={[priced]} wallets={wallets}/>);
    const amount = screen.getByLabelText('Amount to send (ETH)');
    fireEvent.change(amount, { target: { value: '1.999999999999999999' } });
    expect(screen.getByText('≈ $4,000.01')).toBeVisible();
    fireEvent.change(amount, { target: { value: '0.000000000000000001' } });
    expect(screen.getByText('< $0.01')).toBeVisible();
    expect(screen.getByRole('button', { name: 'Continue' })).toBeDisabled();
  });
  it('rejects a late preview after the amount changes and fixes scanned destinations', async () => {
    let complete!: (result: ChainTransferPreviewData) => void;
    const resolve = vi.fn(async () => target()), preview = vi.fn(() => new Promise<ChainTransferPreviewData>(r => { complete = r; }));
    await setup(<PreparationForm request={target().receiveCode} networks={networks} wallets={wallets} resolve={resolve} preview={preview}/>);
    expect(await screen.findByRole('button', { name: 'Chain Base Sepolia' })).toBeDisabled();
    expect(screen.getByRole('button', { name: 'Asset ETH' })).toBeDisabled(); expect(screen.getByLabelText('Recipient address')).toHaveAttribute('readonly');
    fireEvent.change(screen.getByLabelText('Amount to send (ETH)'), { target: { value: '1' } });
    fireEvent.click(screen.getByRole('button', { name: 'Continue' }));
    fireEvent.change(screen.getByLabelText('Amount to send (ETH)'), { target: { value: '2' } });
    await act(async () => complete(result('1')));
    expect(screen.queryByRole('button', { name: 'Choose payment wallet' })).toBeNull();
  });
});

describe('asset detail actions', () => {
  const token = network.assets[1]!.id;
  const second: ViewingWallet = { ...wallets[0]!, id: 'second', name: 'Second',
    accounts: [{ network: 'base', address: '0x0000000000000000000000000000000000000002' }] };
  const initial = { wallet: second.id, network: network.id, asset: token };

  it('only accepts one complete asset selection and resolves it against the current wallet and catalog', () => {
    for (const [path, page] of [['/receive', 'receive'], ['/chain-transfer', 'transfer']] as const) {
      const query = new URL(assetRoute(path, initial), 'https://localhost').search;
      expect(assetSelection(new URLSearchParams(query), page)).toEqual(initial);
      for (const extra of ['&wallet=local', '&request=recipient', '&amount=1']) {
        expect(assetSelection(new URLSearchParams(query + extra), page)).toBeNull();
      }
      expect(assetSelection(new URLSearchParams('wallet=local&asset=' + token), page)).toBeNull();
    }
    expect(selectionAvailable(initial, [second], networks)).toBe(true);
    expect(selectionAvailable(initial, wallets, networks)).toBe(false);
    expect(selectionAvailable(initial, [second], [{ ...network, assets: [network.assets[0]!] }])).toBe(false);
    expect(selectionAvailable({ ...initial, wallet: 'external' }, wallets, networks)).toBe(false);
  });

  it('never renders a default receive code while restoring or after the selected wallet disappears', async () => {
    const source = { wallets, error: undefined, connectionError: false, refresh: vi.fn(), loading: true };
    const catalog = { networks, error: undefined, retry: vi.fn(), loading: false };
    const resolve = vi.fn(async () => target());
    const view = (loading: boolean) => <AssetActionBoundary selection={initial} source={{ ...source, loading }} catalog={catalog}>
      <ChainReceiveForm wallets={wallets} networks={networks} tabs={null} initial={initial} resolve={resolve}/>
    </AssetActionBoundary>;
    const i18n = await createAppI18n('user', appResources, 'en');
    const wrapped = (loading: boolean) => <I18nextProvider i18n={i18n}><MemoryRouter initialEntries={['/receive?tab=chain&wallet=removed']}>{view(loading)}</MemoryRouter></I18nextProvider>;
    const rendered = render(wrapped(true));
    expect(screen.queryByRole('alert')).toBeNull();
    rendered.rerender(wrapped(false));
    expect(await screen.findByRole('alert')).toHaveTextContent('no longer available');
    expect(screen.getByRole('link', { name: 'Choose again' })).toHaveAttribute('href', '/receive?tab=chain');
    expect(screen.queryByRole('img')).toBeNull();
    expect(resolve).not.toHaveBeenCalled();
  });

  it('prepares the chosen token without using the source wallet as the recipient and allows an explicit wallet change', async () => {
    const preview = vi.fn(async () => ({ ...result('1.25'), target: target(token) }));
    await setup(<PreparationForm wallets={[wallets[0]!, second]} initial={initial} networks={networks} request="" preview={preview}/>);
    expect(screen.getByRole('button', { name: 'Asset USDC' })).toBeEnabled();
    expect(screen.getByLabelText('Recipient address')).toHaveValue('');
    fireEvent.change(screen.getByLabelText('Recipient address'), { target: { value: address } });
    fireEvent.change(screen.getByLabelText('Amount to send (USDC)'), { target: { value: '1.25' } });
    fireEvent.click(screen.getByRole('button', { name: 'Continue' }));
    fireEvent.click(await screen.findByRole('button', { name: 'Choose payment wallet' }));
    expect(screen.getByRole('button', { name: 'Second · Built-in' })).toHaveAttribute('aria-pressed', 'true');
    fireEvent.change(screen.getByLabelText('Built-in wallet account'), { target: { value: 'local' } });
    fireEvent.click(screen.getByRole('button', { name: 'Back' }));
    expect(screen.getByRole('button', { name: 'Choose payment wallet' })).toBeVisible();
    fireEvent.click(screen.getByRole('button', { name: 'Choose payment wallet' }));
    expect(screen.getByRole('button', { name: 'Second · Built-in' })).toHaveAttribute('aria-pressed', 'true');
    fireEvent.change(screen.getByLabelText('Built-in wallet account'), { target: { value: 'local' } });
    fireEvent.click(screen.getByRole('button', { name: 'Use built-in wallet' }));
    expect(screen.getByText('Primary · Built-in')).toBeVisible();
    expect(screen.getByRole('button', { name: 'Confirm payment' })).toBeDisabled();
    expect(preview.mock.calls[0]).toEqual([{network: network.id, assetId: token, amount: '1.25', address}, networks, expect.any(AbortSignal)]);
  });
});
