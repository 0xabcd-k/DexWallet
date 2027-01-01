import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { MemoryRouter } from 'react-router';
import { createAppI18n, I18nextProvider } from '@dexwallet/i18n';
import type { Wallet, WalletInfoRemote } from '@tonconnect/sdk';
import { expect, it, vi } from 'vitest';
import { appResources } from '../../apps/user/src/locales';
import type { ConnectionState } from '../../apps/user/src/app/native/ton';
import { APP_RETURN_URL, installNativeLifecycle } from '../../apps/user/src/app/native/lifecycle';
import { ConnectedWallet } from '../../apps/user/src/view/wallet-connections';

async function setup() {
  const openUrl = vi.fn(async (_: { url: string }) => ({ completed: true }));
  const i18n = await createAppI18n('user', appResources, 'en');
  let state: ConnectionState = { connecting: false, restoring: false, wallet: null };
  const listeners = new Set<() => void>();
  function status(wallet: Wallet | null, connecting = false) {
    state = { wallet, connecting, restoring: false };
    listeners.forEach(fn => fn());
  }
  const provider = { appName: 'mobile', name: 'My Wallet', platforms: ['android'], imageUrl: '', aboutUrl: 'https://example.test/wallet',
    universalLink: 'https://example.test/connect', bridgeUrl: 'https://example.test/bridge' } satisfies WalletInfoRemote;
  const connection = {
    getSnapshot: () => state,
    subscribe(fn: () => void) { listeners.add(fn); return () => { listeners.delete(fn); }; },
    wallets: async (): Promise<WalletInfoRemote[]> => [provider],
    connect: vi.fn(async (choice: WalletInfoRemote) => { status(null, true); return choice.universalLink; }),
    disconnect: vi.fn(async () => status(null)), cancel: vi.fn(async () => status(null)), dispose: vi.fn(),
  };
  render(<I18nextProvider i18n={i18n}><MemoryRouter><ConnectedWallet connection={connection} launcher={{ openUrl }}/></MemoryRouter></I18nextProvider>);
  await screen.findByRole('button', { name: provider.name });
  return { connection, status, provider, openUrl };
}

const click = (name: string) => fireEvent.click(screen.getByRole('button', { name }));
const wallet = { device: { appName: 'mobile' }, account: { address: '0:' + 'b'.repeat(64), chain: '-3' } } as Wallet;

it('preserves the pending provider across warm returns and requires a connector event, including on reconnect', async () => {
  const { connection, status, openUrl } = await setup();
  click('My Wallet');
  await screen.findByRole('button', { name: 'Open My Wallet' });
  let onOpen!: (input: { url: string }) => void;
  const app = {
    addListener: async (event: string, callback: typeof onOpen) => { if (event === 'appUrlOpen') onOpen = callback; },
    getLaunchUrl: async () => undefined,
  };
  const navigate = vi.fn();
  await installNativeLifecycle({ navigate, state: { location: { pathname: '/wallet-connections' } } } as unknown as Parameters<typeof installNativeLifecycle>[0],
    app as unknown as Parameters<typeof installNativeLifecycle>[1]);
  onOpen({ url: APP_RETURN_URL });
  expect(navigate).not.toHaveBeenCalled();
  click('Check connection');
  expect(screen.getByRole('status')).toHaveTextContent('No connection confirmed');
  click('Open My Wallet');
  await waitFor(() => expect(openUrl).toHaveBeenCalledTimes(2));
  expect(connection.connect).toHaveBeenCalledOnce();
  act(() => status(wallet));
  expect(await screen.findByText(wallet.account.address)).toBeInTheDocument();
  expect(screen.getByText('TON Testnet')).toBeInTheDocument();
  act(() => status(null));
  expect(screen.queryByText(wallet.account.address)).toBeNull();
  click('Reconnect');
  await screen.findByRole('button', { name: 'Open My Wallet' });
  expect(connection.connect).toHaveBeenCalledTimes(2);
  act(() => status(wallet));
  click('Disconnect');
  await screen.findByRole('button', { name: 'My Wallet' });
  expect(connection.disconnect).toHaveBeenCalledOnce();
  expect(connection.connect).toHaveBeenCalledTimes(2);
});

it('keeps the selected provider and website on launch failure and cancels a pending retry on back', async () => {
  const { provider, connection, openUrl } = await setup();
  openUrl.mockResolvedValueOnce({ completed: false });
  click('My Wallet');
  await screen.findByRole('heading', { name: 'Unable to open My Wallet' });
  expect(screen.getByRole('link', { name: /Website/ })).toHaveAttribute('href', provider.aboutUrl);
  expect(connection.cancel).toHaveBeenCalledOnce();
  click('Open My Wallet');
  await screen.findByRole('button', { name: 'Check connection' });
  click('Back');
  await screen.findByRole('button', { name: 'My Wallet' });
  expect(connection.cancel).toHaveBeenCalledTimes(2);
  expect(connection.connect).toHaveBeenLastCalledWith(provider);
});
