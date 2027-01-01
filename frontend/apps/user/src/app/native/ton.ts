import TonConnect, { type Wallet, type WalletInfoRemote, isWalletInfoRemote } from '@tonconnect/sdk';
import { tonStorage } from './ton-storage';
import { APP_RETURN_URL } from './lifecycle';

function secureEndpoint(value: string) {
  try {
    const url = new URL(value);
    return url.protocol === 'https:' && !url.username && !url.password;
  } catch { return false; }
}

// Only use app-specific launch schemes that have been checked on Android.
// Other Android providers use their directory HTTPS universal link.
function walletLaunchUrl(wallet: WalletInfoRemote) {
  // Keeper Android 26.10.4 does not handle the directory's tonkeeper-tc:// scheme.
  if (wallet.appName === 'tonkeeper') return new URL('tonkeeper://ton-connect');
  if (wallet.appName === 'mytonwallet' && wallet.deepLink === 'mytonwallet-tc://') return new URL(wallet.deepLink);
  return new URL(wallet.universalLink);
}

export interface ConnectionState { wallet: Wallet | null; restoring: boolean; connecting: boolean; error?: unknown }
export function createTonConnection(userIdx: string, manifestUrl: string) {
  return createConnection(tonStorage(userIdx), manifestUrl);
}

// A read-only payment preview must not replace the saved connection, even if
// the wallet is switched, cancelled or returns an account on the wrong network.
export function createPreviewConnection(manifestUrl: string) {
  const items = new Map<string, string>();
  return createConnection({
    getItem: async key => items.get(key) ?? null,
    setItem: async (key, value) => { items.set(key, value); },
    removeItem: async key => { items.delete(key); },
    clear: async () => items.clear(), close: () => items.clear(),
  }, manifestUrl);
}

function createConnection(storage: ReturnType<typeof tonStorage>, manifestUrl: string) {
  const manifest = new URL(manifestUrl);
  if (manifest.protocol !== 'https:' || manifest.username || manifest.password) throw new Error('TON manifest requires public HTTPS');
  const connector = new TonConnect({ manifestUrl: manifest.href, storage, analytics: { mode: 'off' } });
  let attempt = new AbortController();
  let state: ConnectionState = { wallet: null, restoring: true, connecting: false };
  const listeners = new Set<() => void>();
  let closed = false;
  const emit = (next: ConnectionState) => { if (!closed) { state = next; listeners.forEach(fn => fn()); } };
  const stop = connector.onStatusChange(wallet => emit({ wallet, restoring: false, connecting: false }), error => emit({ ...state, restoring: false, connecting: false, error }));
  const restored = connector.restoreConnection({ openingDeadlineMS: 10000, signal: attempt.signal }).then(() => emit({ wallet: connector.wallet, restoring: false, connecting: false }), error => emit({ ...state, restoring: false, error }));
  async function disconnect() {
    const completed = connector.disconnect();
    // Forget locally before awaiting the bridge, including if the view closes.
    try { await storage.clear(); } finally { await completed; }
    emit({ wallet: null, restoring: false, connecting: false });
  }
  return {
    getSnapshot: () => state,
    subscribe(fn: () => void) { listeners.add(fn); return () => { listeners.delete(fn); }; },
    async wallets(): Promise<WalletInfoRemote[]> {
      return (await connector.getWallets()).filter(isWalletInfoRemote).filter(wallet =>
        wallet.platforms.includes('android') && secureEndpoint(wallet.bridgeUrl) && secureEndpoint(wallet.universalLink));
    },
    async connect(wallet: WalletInfoRemote) {
      await restored;
      if (closed) throw new Error('Wallet connection view closed');
      if (state.wallet) await disconnect();
      if (closed) throw new Error('Wallet connection view closed');
      attempt = new AbortController();
      const link = connector.connect({ universalLink: wallet.universalLink, bridgeUrl: wallet.bridgeUrl }, undefined, { signal: attempt.signal });
      const url = walletLaunchUrl(wallet);
      url.search = new URL(link).search;
      url.searchParams.set('ret', APP_RETURN_URL);
      emit({ wallet: null, restoring: false, connecting: true });
      return url.href;
    },
    disconnect,
    async cancel() {
      if (connector.wallet) await disconnect();
      attempt.abort();
      await storage.clear();
      emit({ wallet: null, restoring: false, connecting: false });
    },
    dispose() { closed = true; stop(); storage.close(); attempt.abort(); connector.pauseConnection(); listeners.clear(); },
  };
}
export type TonConnection = ReturnType<typeof createTonConnection>;
