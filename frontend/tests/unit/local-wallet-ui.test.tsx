import { Buffer } from 'node:buffer';
import { StrictMode } from 'react';
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { createAppI18n, I18nextProvider } from '@dexwallet/i18n';
import { appResources } from '../../apps/user/src/locales';
import { MemoryRouter } from 'react-router';
import { WalletManager } from '../../apps/user/src/view/local-wallets';
import type { NativeWalletVault, PrivacyState } from '../../apps/user/src/app/native/local-wallet/bridge';
import { boundaries, mnemonic, tonMnemonic } from './local-wallet-fixture';

vi.mock('@capacitor/app', () => ({ App: { getState: async () => ({ isActive: true }) } }));
async function setup(corrupt = false) {
  const f = boundaries();
  if (corrupt) f.metadata.set('dexwallet:wallet-catalog:v1:ui-user', 'broken');
  let state: PrivacyState = { token: '', active: true, revision: 0 };
  const listeners = new Set<(state: PrivacyState) => void>();
  const vault: NativeWalletVault = {
    ...f.vault, openSecuritySettings: vi.fn(async () => {}),
    async addListener(_event, listener) { listeners.add(listener); return { async remove() { listeners.delete(listener); } }; },
    async protect({ token }) { state = { token, active: true, revision: state.revision + 1 }; return state; },
    acknowledge: vi.fn(async () => {}),
    async unprotect() {},
  };
  const i18n = await createAppI18n('user', appResources, 'en');
  const view = render(<StrictMode><I18nextProvider i18n={i18n}><MemoryRouter><WalletManager userIdx="ui-user" vault={vault} catalog={f.catalog}/></MemoryRouter></I18nextProvider></StrictMode>);
  await screen.findByRole('button', { name: corrupt ? 'Refresh wallet records' : 'Create wallet' });
  function privacy(active: boolean) { state = { ...state, active, revision: state.revision + 1 }; for (const listener of listeners) listener(state); }
  return { ...f, vault, privacy, view, listeners };
}
const click = (name: string) => fireEvent.click(screen.getByRole('button', { name }));
const fill = (label: string, value: string) => fireEvent.change(screen.getByLabelText(label), { target: { value } });
async function create() {
  click('Create wallet'); fill('Wallet name', 'Primary'); click('Create and save on this device');
  await screen.findByRole('heading', { name: 'Primary' });
}
function addresses() { return [...document.querySelectorAll('[data-testid^="address-"]')].map(e => e.textContent); }
describe('built-in wallet management', () => {
  it('creates, checks a backup, removes with acknowledgement and imports the same addresses', async () => {
    const f = await setup(); await create();
    expect(screen.queryByRole('button', { name: 'Create wallet' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Import wallet' })).toBeNull();
    expect(within(screen.getByRole('navigation')).getAllByRole('link').map(a => a.getAttribute('href'))).toEqual([
      '/wallet-connections', '/chain-assets', '/sol-supplements', '/sol-surplus',
    ]);
    click('Receiving addresses');
    const original = addresses();
    expect(original).toHaveLength(5);
    click('Back');
    expect(screen.getByText('Backup not checked')).toBeInTheDocument();
    click('Back up recovery phrase'); click('Verify and view recovery phrase');
    const list = await screen.findByRole('list');
    expect(screen.queryByRole('navigation')).toBeNull();
    const words = within(list).getAllByRole('listitem').map(e => e.textContent!);
    expect(words).toHaveLength(24);
    click('I wrote them down — check backup');
    const inputs = screen.getAllByRole('textbox');
    for (const input of inputs) fireEvent.change(input, { target: { value: 'incorrect' } });
    click('Confirm backup');
    await screen.findByText('The words do not match. Check your backup and try again.');
    expect([...f.metadata.values()][0]).toContain('"backedUp":false');
    for (const input of inputs) {
      const number = Number(input.closest('label')!.textContent!.match(/\d+/)![0]);
      fireEvent.change(input, { target: { value: words[number - 1] } });
    }
    click('Confirm backup'); await screen.findByText('Backup check completed. Keep the recovery phrase safe.');
    expect(document.querySelector('[data-private]')).toBeNull();
    click('Remove from this device'); expect(screen.getByRole('button', { name: 'Confirm removal' })).toBeDisabled();
    fireEvent.click(screen.getByRole('checkbox')); click('Confirm removal');
    await screen.findByRole('button', { name: 'Create wallet' });
    expect(f.secrets.size).toBe(0);
    click('Import wallet'); fill('Wallet name', 'Restored'); fill('Recovery phrase', words.join(' '));
    click('Check recovery addresses'); await screen.findByRole('button', { name: 'Confirm addresses and save' });
    expect(addresses()).toEqual(original); expect(screen.queryByLabelText('Recovery phrase')).toBeNull();
    click('Confirm addresses and save'); await screen.findByRole('heading', { name: 'Restored' });
    click('Receiving addresses');
    expect(addresses()).toEqual(original); expect(f.secrets.size).toBe(1);
    expect([...f.metadata.values()].join()).not.toContain(words.join(' '));
  });
  it('previews only the two TON networks, keeps V4R2 after saving, and forgets the input on back', async ({ onTestFinished }) => {
    // Node TON Crypto returns Buffer instances. Use their Uint8Array realm for the SDK's instanceof check in jsdom.
    vi.stubGlobal('Uint8Array', Object.getPrototypeOf(Buffer));
    onTestFinished(() => { vi.unstubAllGlobals(); });
    const f = await setup();
    click('Import wallet'); fill('Wallet name', 'TON only');
    fireEvent.click(screen.getByRole('radio', { name: /TON native/ }));
    fireEvent.change(screen.getByRole('combobox'), { target: { value: 'v4r2' } });
    fill('Recovery phrase', mnemonic); click('Check recovery addresses');
    await screen.findByText('Unrecognized recovery phrase');
    expect(f.control.puts).toBe(0);
    click('Go back and edit');
    fill('Recovery phrase', tonMnemonic); click('Check recovery addresses');
    await screen.findByRole('heading', { name: 'Check recovery addresses' });
    const preview = addresses();
    expect(preview).toHaveLength(2);
    expect(screen.getByText('TON Testnet · V4R2')).toBeInTheDocument();
    expect(f.control.puts).toBe(0);
    click('Back');
    expect(screen.getByLabelText('Recovery phrase')).toHaveValue('');
    expect(screen.getByRole('combobox')).toHaveValue('v4r2');
    fill('Recovery phrase', tonMnemonic); click('Check recovery addresses');
    await screen.findByRole('button', { name: 'Confirm addresses and save' });
    click('Confirm addresses and save'); await screen.findByRole('heading', { name: 'TON only' });
    click('Receiving addresses');
    expect(addresses()).toEqual(preview);
    expect(screen.getByText('TON Mainnet · V4R2')).toBeInTheDocument();
    expect(f.control.puts).toBe(1);
  });
  it('opens device security settings and rechecks without automatically saving', async () => {
    const f = await setup();
    f.control.secure = false;
    click('Create wallet'); fill('Wallet name', 'Waiting'); click('Create and save on this device');
    await screen.findByRole('heading', { name: 'Screen lock required' });
    click('Open security settings');
    expect(f.vault.openSecuritySettings).toHaveBeenCalledOnce();
    f.control.secure = true;
    click('I’ve set it up. Check again');
    await screen.findByRole('button', { name: 'Create and save on this device' });
    expect(f.control.puts).toBe(0);
    expect(screen.getByLabelText('Wallet name')).toHaveValue('Waiting');
  });
  it('never reports success after a lost removal response, and requires consent to remove the remaining record', async () => {
    const f = await setup(); await create(); f.control.loseRemoveReply = true;
    click('Remove from this device'); fireEvent.click(screen.getByRole('checkbox')); click('Confirm removal');
    await screen.findByRole('alert');
    expect(screen.queryByText('Wallet removed from this device.')).toBeNull();
    expect(screen.getByRole('button', { name: 'Confirm removal' })).toBeDisabled();
    click('Back');
    expect(screen.queryByRole('button', { name: 'Create wallet' })).toBeNull();
    click('Restore from your backup');
    expect(screen.getByRole('heading', { name: 'Wallet unavailable' })).toBeInTheDocument();
    click('Remove from this device');
    expect(screen.getByRole('button', { name: 'Confirm removal' })).toBeDisabled();
  });
  it('does not treat a failed catalog read as an empty wallet', async () => {
    const f = await setup(true);
    expect(screen.getByRole('link', { name: /TON wallet/ })).toHaveAttribute('href', '/wallet-connections');
    expect(screen.queryByRole('button', { name: 'Create wallet' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Import wallet' })).toBeNull();
    expect(f.control.puts).toBe(0);
    f.metadata.clear();
    click('Refresh wallet records');
    await screen.findByRole('button', { name: 'Create wallet' });
  });
  it('returns to the original record after a lost save response without creating a second wallet', async () => {
    const f = await setup();
    f.control.losePutReply = true;
    await create();
    expect(screen.queryByRole('button', { name: 'Create wallet' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Import wallet' })).toBeNull();
    click('Unlock and check record');
    expect(f.control.puts).toBe(1);
    click('Unlock and check record');
    await screen.findByRole('button', { name: 'Back up recovery phrase' });
    expect(f.control.puts).toBe(1);
    expect(f.secrets.size).toBe(1);
  });
  it('leaves no wallet behind when system confirmation is cancelled', async () => {
    const f = await setup(); f.control.rejectPut = 'VAULT_CANCELLED';
    click('Create wallet'); fill('Wallet name', 'Cancelled'); click('Create and save on this device');
    await screen.findByText('Device confirmation was cancelled.');
    expect(f.secrets.size).toBe(0); expect(JSON.parse([...f.metadata.values()][0]!).items).toEqual([]);
    click('Cancel'); expect(screen.queryByRole('heading', { name: 'Cancelled' })).toBeNull();
  });
  it('shows a missing local key after an uncertain save without offering an impossible unlock', async () => {
    const f = await setup(); f.control.rejectPut = 'VAULT_STORAGE_FAILED';
    click('Create wallet'); fill('Wallet name', 'Interrupted'); click('Create and save on this device');
    await screen.findByRole('heading', { name: 'Interrupted' });
    expect(screen.queryByRole('button', { name: 'Create wallet' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Import wallet' })).toBeNull();
    expect(screen.getByText('Local key record is missing. Restore from your backup or remove this entry.')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Unlock and check record' })).toBeNull();
    expect(f.control.puts).toBe(1);
  });
  it('clears revealed words and import drafts on background, before acknowledging the foreground cover', async () => {
    const f = await setup(); await create(); click('Back up recovery phrase'); click('Verify and view recovery phrase'); await screen.findByRole('list');
    f.vault.acknowledge = vi.fn(async () => { expect(document.querySelector('[data-private]')).toBeNull(); });
    act(() => f.privacy(false)); expect(document.querySelector('[data-private]')).toBeNull();
    act(() => f.privacy(true)); await waitFor(() => expect(f.vault.acknowledge).toHaveBeenCalled());
    f.view.unmount(); expect(f.listeners.size).toBe(0);
    const draft = await setup();
    click('Import wallet'); fill('Wallet name', 'Draft'); fill('Recovery phrase', mnemonic);
    act(() => draft.privacy(false)); act(() => draft.privacy(true));
    expect(screen.getByLabelText('Recovery phrase')).toHaveValue('');
    draft.view.unmount(); expect(draft.listeners.size).toBe(0);
  });
  it('does not reveal a late unlock result after the page loses foreground', async () => {
    const f = await setup(); await create();
    let finish!: () => void;
    const original = f.vault.get;
    f.vault.get = async value => { const result = await original(value); await new Promise<void>(resolve => { finish = resolve; }); return result; };
    click('Back up recovery phrase'); click('Verify and view recovery phrase'); await waitFor(() => expect(finish).toBeTypeOf('function'));
    act(() => f.privacy(false)); await act(async () => finish());
    act(() => f.privacy(true));
    await screen.findByText('The wallet view was closed or hidden. Unlock again to view recovery words.');
    expect(document.querySelector('[data-private]')).toBeNull();
  });
});
