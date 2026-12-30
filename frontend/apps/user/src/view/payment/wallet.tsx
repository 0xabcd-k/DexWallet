import type { TonConnection } from '../../app/native/ton';
import { useEffect, useRef, useState, type ReactNode } from 'react';
import { useTranslation } from '@dexwallet/i18n';
import { ReviewPage } from './review';
import { TonBrands } from './ton-brands';

export type PaymentWallet = { id: string; name: string; address: string; source?: 'local' | 'external'; connection?: TonConnection };

export function usePaymentSources(wallets: PaymentWallet[]) {
  const [selected, setSelected] = useState('');
  const [temporary, setTemporary] = useState<PaymentWallet>();
  useEffect(() => {
    const connection = temporary?.connection;
    if (!connection) return;
    const stop = connection.subscribe(() => {
      if (connection.getSnapshot().wallet?.account.address !== temporary.address) {
        setTemporary(undefined);
        setSelected(id => id === temporary.id ? '' : id);
      }
    });
    return () => { stop(); connection.dispose(); };
  }, [temporary]);
  const sources = temporary ? [...wallets.filter(w => w.source !== 'external'), temporary] : wallets;
  return { sources, selected, setSelected, setTemporary };
}

export function WalletSelection({ wallets, selected, network, children, cancel, useWallet, tonNetwork, externalDetails, searchable }: {
  wallets: PaymentWallet[]; selected: string; network: string; children: ReactNode;
  cancel: () => void; useWallet: (wallet: PaymentWallet, connected?: PaymentWallet) => void;
  searchable?: boolean; tonNetwork?: string | undefined; externalDetails?: (wallet: PaymentWallet) => ReactNode;
}) {
  const { t } = useTranslation();
  const [draft, setDraft] = useState(selected);
  const [brands, setBrands] = useState(false);
  const [connected, setConnected] = useState<PaymentWallet>();
  const candidate = useRef<TonConnection>();
  useEffect(() => () => candidate.current?.dispose(), []);
  useEffect(() => connected?.connection?.subscribe(() => {
    if (!connected.connection?.getSnapshot().wallet) {
      setConnected(undefined); setDraft(''); candidate.current?.dispose();
    }
  }), [connected]);
  const [search, setSearch] = useState('');
  const matches = (w: PaymentWallet) => [w.name, w.address, t(w.source === 'external' ? 'chainExternal' : 'chainLocal')]
    .some(value => value.toLowerCase().includes(search.trim().toLowerCase()));
  const internal = wallets.filter(w => w.source !== 'external' && matches(w));
  const local = internal.find(w => w.id === draft) ?? internal[0];
  const remoteWallet = connected ?? wallets.find(w => w.source === 'external');
  const external = remoteWallet && matches(remoteWallet) ? remoteWallet : undefined;
  const chosen = external?.id === draft ? external : internal.find(w => w.id === draft);
  function card(wallet: PaymentWallet | undefined, remote: boolean) {
    const label = t(remote ? 'chainExternal' : 'chainLocal');
    return <button type="button" className="source-card" aria-pressed={!!wallet && wallet === chosen}
      aria-label={wallet ? `${wallet.name} · ${label}` : label}
      disabled={!wallet && !(remote && tonNetwork)} onClick={() => wallet ? setDraft(wallet.id) : setBrands(true)}>
      <svg viewBox="0 0 24 24" aria-hidden="true">{remote
        ? <path d="M10 7H5a2 2 0 0 0-2 2v10a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2v-5M13 3h8v8M21 3 10 14"/>
        : <path d="M5 7h15a1 1 0 0 1 1 1v11a1 1 0 0 1-1 1H5a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2h12v3M21 11h-5a2 2 0 1 0 0 4h5"/>}</svg>
      <span><b>{label}</b>{wallet ? <><small>{wallet.name}</small><bdi>{wallet.address}</bdi></>
        : <small>{t(remote && tonNetwork ? 'nativeConnect' : 'reviewUnavailable')}</small>}</span>
      <i aria-hidden="true"/>
    </button>;
  }
  return <ReviewPage key={brands ? 'brands' : 'wallets'} title={t(brands ? 'reviewBrands' : 'chainChooseWallet')}
    back={brands ? () => setBrands(false) : cancel}>
    <div className="source-context"><small>{network}</small>{children}</div>
    {brands && tonNetwork ? <TonBrands network={tonNetwork} connected={wallet => {
      candidate.current?.dispose(); candidate.current = wallet.connection;
      setSearch(''); setConnected(wallet); setDraft(wallet.id); setBrands(false);
    }}/> : <>
      {searchable && <input type="search" value={search} aria-label={t('nativeSearch')} placeholder={t('nativeSearch')}
        onChange={e => setSearch(e.target.value)}/>}
      {(!search.trim() || local) && card(local, false)}
      {internal.length > 1 && <label>{t('reviewAccount')}
        <select value={local?.id} onChange={e => setDraft(e.target.value)}>
          {internal.map(w => <option key={w.id} value={w.id}>{w.name} · {w.address}</option>)}
        </select>
      </label>}
      {(!search.trim() || external) && card(external, true)}
      {external && chosen === external && externalDetails?.(external)}
      {external && tonNetwork && <button type="button" className="review-link" onClick={() => setBrands(true)}>{t('reviewSwitchExternal')}</button>}
      {!local && !external && (search.trim() || !tonNetwork) && <p role="status">{t(search.trim() ? 'topUpNoMatch' : 'chainNoCompatibleWallet')}</p>}
      <button type="button" className="review-primary" disabled={!chosen} onClick={() => {
        if (chosen) {
          // Hand off a newly connected source even when the payer uses the local account.
          // Reopening the picker can still show both options.
          if (connected) {
            candidate.current = undefined;
            useWallet(chosen, connected);
          } else useWallet(chosen);
        }
      }}>
        {t(chosen ? chosen.source === 'external' ? 'reviewUseExternal' : 'reviewUseLocal' : 'reviewUse')}
      </button>
    </>}
  </ReviewPage>;
}
