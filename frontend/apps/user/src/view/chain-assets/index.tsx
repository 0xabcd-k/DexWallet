import { useEffect, useMemo, useState } from 'react';
import { Link } from 'react-router';
import { useTranslation } from '@dexwallet/i18n';
import type { ChainNetwork } from '@dexwallet/api-contract/platform';
import { Failure, RequireAuth, useAuth } from '../../auth/context';
import { getCatalog, getQuantities } from '../../app/native/chain-assets/api';
import { favoritesStore, type ViewingWallet } from '../../app/native/chain-assets/wallets';
import { nativeCatalog } from '../../app/native/local-wallet/bridge';
import { useViewingWallets } from '../../app/native/chain-assets/use-wallets';
import { useChainCatalog } from '../chain-transfer/sources';
import { AssetIcon, AssetPicker } from './picker';
import { useHoldings, type Holding, type Selection } from './holdings';
import './style.less';

export default function ChainAssets() {
  const { session } = useAuth();
  return <RequireAuth>{session.credential && <WalletAssets key={session.generation} userIdx={session.credential.idx}/>}</RequireAuth>;
}
function WalletAssets({ userIdx }: { userIdx: string }) {
  const { t } = useTranslation();
  const { wallets, loading, error, connectionError, refresh } = useViewingWallets(userIdx);
  const favorites = useMemo(() => favoritesStore(userIdx, nativeCatalog), [userIdx]);
  // Never silently show an external balance if local metadata could not be read.
  const wallet = wallets.find(w => w.source === 'local') ?? wallets[0];
  if (loading) return <p role="status">{t('common:loading')}</p>;
  if (error !== undefined || !wallet) return <div className="asset-page">
    {error !== undefined ? <Failure error={error}/> : connectionError
      ? <p role="alert">{t('nativeConnectionFailed')}</p> : <p>{t('chainNoWallet')}</p>}
    <Link to="/settings" state={{ from: '/chain-assets' }}>{t('settingsWallets')}</Link>
    <button type="button" onClick={refresh}>{t('common:retry')}</button>
  </div>;
  return <AssetBrowser key={wallet.id} wallet={wallet} favorites={favorites}/>;
}

interface BrowserProps {
  wallet: ViewingWallet;
  favorites: ReturnType<typeof favoritesStore>;
  catalog?: typeof getCatalog;
  quantities?: typeof getQuantities;
}
export function AssetBrowser({ wallet, favorites, catalog = getCatalog, quantities = getQuantities }: BrowserProps) {
  const { t } = useTranslation();
  const { networks, error, loading, retry } = useChainCatalog(catalog);
  const [initial, setInitial] = useState<string[] | null>();
  useEffect(() => {
    let active = true;
    void favorites.read().then(ids => { if (active) setInitial(ids); }, () => { if (active) setInitial(null); });
    return () => { active = false; };
  }, [favorites]);
  if (loading || initial === undefined) return <p role="status">{t('common:loading')}</p>;
  if (!networks.length) return <div className="asset-page">
    <Failure error={error}/><button type="button" onClick={retry}>{t('common:retry')}</button>
  </div>;
  return <AssetQuery wallet={wallet} favorites={favorites} networks={networks} initial={initial} quantities={quantities}/>;
}

const noFavorites: string[] = [];
function AssetQuery({ wallet, favorites, networks, initial, quantities }: Required<Omit<BrowserProps, 'catalog'>> & {
  networks: ChainNetwork[]; initial: string[] | null;
}) {
  const { t } = useTranslation();
  const [stars, setStars] = useState(initial ?? noFavorites);
  const [saving, setSaving] = useState(false);
  const [saveError, setSaveError] = useState(false);
  const { selected, select, refresh, holding } = useHoldings(wallet, networks, initial ?? noFavorites, quantities);
  const { network, asset } = selected;
  const current = holding(selected);
  const starred = stars.includes(asset.id);
  const needsNetwork = saving || network.assets.some(coin => stars.includes(coin.id));
  const entries = networks.flatMap(n => n.assets.map(a => ({ network: n, asset: a })));
  const saved = stars.map(id => entries.find(item => item.asset.id === id)).filter(item => item !== undefined);
  async function toggle() {
    const next = starred ? stars.filter(id => id !== asset.id) : [...stars, asset.id];
    setSaving(true);
    setSaveError(false);
    try { await favorites.write(next); setStars(next); }
    catch { setSaveError(true); }
    finally { setSaving(false); }
  }
  return <section className="asset-page">
    <AssetPicker networks={networks} current={selected} onChange={next => select(next, needsNetwork)}/>
    <div className="asset-card">
      <div className="asset-top">
        <span>{t('assetHolding')}</span>
        <button type="button" aria-pressed={starred} disabled={!initial || saving} onClick={() => void toggle()}>
          <svg viewBox="0 0 24 24" aria-hidden="true"><path d="m12 2 3 6.3 7 1-5 5 1.2 7-6.2-3.4-6.2 3.4 1.2-7-5-5 7-1z"/></svg>
          {t(starred ? 'assetSaved' : 'assetSave')}
        </button>
      </div>
      <div aria-live="polite"><Amount item={selected} value={current} primary/></div>
      {current !== undefined && current !== 'disabled' && current !== 'noAddress' &&
        <button type="button" className="asset-refresh" onClick={refresh}>
          <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M20 11a8 8 0 1 0-2 6M20 5v6h-6"/></svg>
          {t(current === 'failed' || current.status !== 'ok' ? 'assetRetry' : 'chainRefresh')}
        </button>}
    </div>
    {network.testnet && <p className="asset-notice">{t('chainTestnet')} {asset.origin === 'test_fixture' && t('chainFixture')}</p>}
    {(initial === null || saveError) && <p role="alert">{t('chainFavoriteFailed')}</p>}
    <h2>{t('assetFavorites')}</h2>
    {saved.length ? <ul className="asset-favorites">{saved.map(item =>
      <li key={item.asset.id}>
        <AssetIcon symbol={item.asset.symbol}/>
        <div><strong>{item.asset.symbol}</strong><small>{t('chainNetwork_' + item.network.id)}</small></div>
        <div><Amount item={item} value={holding(item)}/></div>
      </li>)}</ul> : initial && <p className="asset-empty">{t('assetFavoritesEmpty')}</p>}
  </section>;
}

function Amount({ item, value, primary }: { item: Selection; value: Holding; primary?: boolean }) {
  const { t } = useTranslation();
  if (value === undefined) return <><strong>…</strong><small role="status">{t('chainLoading')}</small></>;
  if (typeof value === 'string' || value.status !== 'ok') {
    const reason = value === 'disabled' ? 'chainDisabled' : value === 'noAddress' ? 'chainNoCompatibleWallet'
      : value !== 'failed' && value.errorCode === 'NETWORK_MISMATCH' ? 'chainNetworkMismatch' : 'assetQueryFailed';
    return <><strong>—</strong><small role={primary ? 'alert' : undefined}>{t(reason)}</small></>;
  }
  return <>
    <strong style={primary ? { fontSize: `clamp(16px, ${160 / (value.quantity.length + item.asset.symbol.length + 1)}cqi, 40px)` } : undefined}>
      {value.quantity}{primary && <span> {item.asset.symbol}</span>}
    </strong>
    <small>{value.referenceUsd === undefined ? t('assetPriceMissing') : displayUSD(value.referenceUsd)}</small>
  </>;
}

// Show cents without converting arbitrary-precision strings to JS numbers.
function displayUSD(value: string) {
  const [whole = '', fraction = ''] = value.split('.');
  if (whole === '0' && fraction.startsWith('00') && /[1-9]/.test(fraction)) return '< $0.01';
  return '≈ $' + whole.replace(/\B(?=(\d{3})+(?!\d))/g, ',') + '.' + fraction.padEnd(2, '0').slice(0, 2);
}
