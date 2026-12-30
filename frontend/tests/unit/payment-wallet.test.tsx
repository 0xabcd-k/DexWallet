import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { createAppI18n, I18nextProvider } from '@dexwallet/i18n';
import { expect, it, vi } from 'vitest';
import { appResources } from '../../apps/user/src/locales';
import * as ton from '../../apps/user/src/app/native/ton';
import { APP_RETURN_URL, installNativeLifecycle } from '../../apps/user/src/app/native/lifecycle';
import { WalletSelection } from '../../apps/user/src/view/payment/wallet';

const address = '0:' + 'a'.repeat(64);
const local = { id: 'local', name: 'Local', address: '0:' + 'b'.repeat(64) };
const previous = { id: 'external', name: 'Saved', source: 'external' as const, address: '0:' + 'c'.repeat(64) };

async function setup() {
  const open = vi.spyOn(window, 'open').mockReturnValue(null);
  const used = vi.fn(), cancel = vi.fn();
  const i18n = await createAppI18n('user', appResources, 'en');
  const attempts: ReturnType<typeof connection>[] = [];
  function connection() {
    let wallet: unknown;
    const listeners = new Set<() => void>();
    return {
      getSnapshot: () => ({ wallet }),
      subscribe(fn: () => void) { listeners.add(fn); return () => { listeners.delete(fn); }; },
      wallets: async () => [
        { appName: 'tonkeeper', name: 'Keeper', platforms: ['android'], imageUrl: '', aboutUrl: 'https://example.test/' },
        { appName: 'mytonwallet', name: 'Other', platforms: ['ios'], imageUrl: '', aboutUrl: '' },
      ],
      connect: vi.fn(async () => 'tonkeeper://ton-connect'),
      dispose: vi.fn(() => listeners.clear()),
      status(chain: string) {
        wallet = { account: { address, chain }, device: { appName: 'tonkeeper' } };
        listeners.forEach(fn => fn());
      },
    };
  }
  vi.spyOn(ton, 'createPreviewConnection').mockImplementation(() => {
    const instance = connection(); attempts.push(instance);
    return instance as unknown as ton.TonConnection;
  });
  render(<I18nextProvider i18n={i18n}>
    <WalletSelection wallets={[local, previous]} selected={local.id} useWallet={used} cancel={cancel}
      network="TON Testnet" tonNetwork="ton-testnet"><b>5 TON</b></WalletSelection>
  </I18nextProvider>);
  fireEvent.click(screen.getByRole('button', { name: 'Change external wallet' }));
  const brand = await screen.findByRole('button', { name: 'Keeper' });
  expect(screen.queryByText('Other')).toBeNull();
  fireEvent.click(brand);
  await waitFor(() => expect(open).toHaveBeenCalledWith('tonkeeper://ton-connect', '_blank'));
  return { used, attempts, cancel };
}

it('requires a matching bridge event and an explicit choice after Android returns to payment', async () => {
  const { used, attempts } = await setup();
  let onOpen!: (input: { url: string }) => void;
  const app = {
    addListener: async (event: string, callback: typeof onOpen) => { if (event === 'appUrlOpen') onOpen = callback; },
    getLaunchUrl: async () => undefined,
  };
  const navigate = vi.fn();
  await installNativeLifecycle({ navigate, state: { location: { pathname: '/pay' } } } as unknown as Parameters<typeof installNativeLifecycle>[0],
    app as unknown as Parameters<typeof installNativeLifecycle>[1]);
  onOpen({ url: APP_RETURN_URL });
  expect(navigate).not.toHaveBeenCalled();
  expect(screen.getByRole('button', { name: 'Cancel connection' })).toBeVisible();
  act(() => attempts.at(-1)!.status('-3'));
  expect(screen.getByText(address)).toBeVisible();
  expect(screen.getByText('5 TON')).toBeVisible();
  fireEvent.click(screen.getByRole('button', { name: 'Local · Built-in' }));
  expect(attempts.at(-1)!.dispose).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole('button', { name: 'Keeper · External' }));
  expect(used).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole('button', { name: 'Use external wallet' }));
  expect(used.mock.calls[0]?.[0]).toMatchObject({ address, source: 'external' });
});

it('rejects a different network and ignores a cancelled connection without replacing the saved source', async () => {
  const { used, attempts } = await setup();
  act(() => attempts.at(-1)!.status('-239'));
  expect(screen.getByRole('alert')).toHaveTextContent('does not match');
  fireEvent.click(screen.getByRole('button', { name: 'Keeper' }));
  fireEvent.click(screen.getByRole('button', { name: 'Cancel connection' }));
  act(() => attempts.at(-1)!.status('-3'));
  fireEvent.click(screen.getByRole('button', { name: 'Back' }));
  expect(screen.getByText(previous.address)).toBeVisible();
  expect(screen.getByRole('button', { name: 'Local · Built-in' })).toHaveAttribute('aria-pressed', 'true');
  expect(used).not.toHaveBeenCalled();
});
