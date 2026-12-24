import { useEffect, useMemo, useState } from 'react';
import { Link, useSearchParams } from 'react-router';
import { Button, Input } from 'antd-mobile';
import { useTranslation } from '@dexwallet/i18n';
import type { ChainNetwork, ChainAssetBalance } from '@dexwallet/api-contract/platform';
import { Failure, RequireAuth, useAuth } from '../../auth/context';
import { getCatalog, getQuantities } from '../../app/native/chain-assets/api';
import { addressFor, favoritesStore, type ViewingWallet } from '../../app/native/chain-assets/wallets';
import { assetRoute } from '../../app/native/chain-assets/selection';
import { nativeCatalog } from '../../app/native/local-wallet/bridge';
import { useViewingWallets } from '../../app/native/chain-assets/use-wallets';
import './style.less';

export default function ChainAssets() {
  const auth = useAuth();
  return <RequireAuth><WalletAssets key={auth.session.credential?.idx} userIdx={auth.session.credential?.idx ?? ''}/></RequireAuth>;
}
function WalletAssets({ userIdx }: { userIdx: string }) {
  const { t } = useTranslation();
  const { wallets, loading, error, connectionError, refresh } = useViewingWallets(userIdx);
  const favorites = useMemo(() => favoritesStore(userIdx, nativeCatalog), [userIdx]);
  return <section className="chain-assets"><h1>{t('chainAssets')}</h1>
    <p>{t('chainReadOnly')}</p>
    {loading && <p role="status">{t('common:loading')}</p>}
    {error !== undefined && <Failure error={error}/>}{connectionError && <p role="alert">{t('nativeConnectionFailed')}</p>}
    <AssetBrowser wallets={wallets} favorites={favorites}/>
    {!loading && !wallets.length && <p>{t('chainNoWallet')}</p>}
    <p><Link to="/receive?tab=chain">{t('receiveChain')}</Link>{' · '}<Link to="/chain-transfer">{t('transferChain')}</Link></p>
    <p><Link to="/local-wallets">{t('localWallets')}</Link>{' · '}<Link to="/wallet-connections">{t('nativeWallets')}</Link></p>
    <p><Link to="/sol-supplements">{t('supplementTitle')}</Link></p>
    <p><Link to="/sol-surplus">{t('surplusTitle')}</Link></p>
    <Button onClick={refresh}>{t('localRefresh')}</Button>
  </section>;
}
interface BrowserProps {
  wallets: ViewingWallet[];
  favorites: ReturnType<typeof favoritesStore>;
  catalog?: typeof getCatalog;
  quantities?: typeof getQuantities;
}
export function AssetBrowser({ wallets, favorites, catalog = getCatalog, quantities = getQuantities }: BrowserProps) {
  const { t } = useTranslation();
  const [networks, setNetworks] = useState<ChainNetwork[]>([]), [catalogError, setCatalogError] = useState<unknown>();
  const [catalogRevision, setCatalogRevision] = useState(0), [catalogLoading, setCatalogLoading] = useState(true);
  const [params, setParams] = useSearchParams();
  const [search, setSearch] = useState('');
  const walletID = params.get('wallet'), networkID = params.get('network');
  const [stars, setStars] = useState<string[]>([]), [favoritesReady, setFavoritesReady] = useState(false), [saving, setSaving] = useState(false), [favoriteError, setFavoriteError] = useState(false);
  const wallet = walletID ? wallets.find(w => w.id === walletID) : wallets[0];
  const compatible = wallet ? networks.filter(n => addressFor(wallet, n)) : [];
  const network = networkID ? compatible.find(n => n.id === networkID) : compatible[0];
  const address = wallet && network ? addressFor(wallet, network) : undefined;
  useEffect(() => {
    const controller = new AbortController(); let active = true; setCatalogError(undefined); setCatalogLoading(true);
    void catalog(controller.signal).then(n => { if (active) setNetworks(n); }, e => { if (active) setCatalogError(e); }).finally(() => { if (active) setCatalogLoading(false); });
    return () => { active = false; controller.abort(); };
  }, [catalog, catalogRevision]);
  useEffect(() => {
    let active = true; setFavoritesReady(false); setStars([]); setFavoriteError(false);
    void favorites.read().then(ids => { if (active) { setStars(ids); setFavoritesReady(true); } }, () => { if (active) setFavoriteError(true); });
    return () => { active = false; };
  }, [favorites]);
  async function toggle(id: string) {
    setSaving(true); setFavoriteError(false); const next = stars.includes(id) ? stars.filter(a => a !== id) : [...stars, id];
    try { await favorites.write(next); setStars(next); } catch { setFavoriteError(true); } finally { setSaving(false); }
  }
  function selectWallet(id: string) {
    const next = wallets.find(w => w.id === id);
    const sameNetwork = next && network && addressFor(next, network);
    setParams({ wallet: id, ...(sameNetwork ? { network: network.id } : {}) }, { replace: true });
    setSearch('');
  }
  const openAsset = params.get('asset');
  const missingSelection = (walletID && !wallet) || (networkID && !network) || (openAsset && !network?.assets.some(a => a.id === openAsset));
  return <>
    {catalogLoading && <p role="status">{t('common:loading')}</p>}
    {catalogError !== undefined && <><Failure error={catalogError}/><Button onClick={() => setCatalogRevision(n => n + 1)}>{t('common:retry')}</Button></>}
    {!!wallets.length && <><label htmlFor="asset-wallet">{t('chainWallet')}</label><select id="asset-wallet" value={wallet?.id ?? ''} onChange={e => selectWallet(e.target.value)}>
      {!wallet && <option value="">{t('chainChooseWallet')}</option>}{wallets.map(w => <option key={w.id} value={w.id}>{w.name} · {t(w.source === 'local' ? 'chainLocal' : 'chainExternal')}</option>)}
    </select></>}
    {!catalogLoading && !!wallets.length && missingSelection &&
      <><p role="alert">{t('chainSelectionUnavailable')}</p><Button onClick={() => setParams({}, { replace: true })}>{t('chainChooseAgain')}</Button></>}
    {wallet && network && address && <>
      <label htmlFor="asset-network">{t('nativeNetwork')}</label><select id="asset-network" value={network.id} onChange={e => { setParams({ wallet: wallet.id, network: e.target.value }, { replace: true }); setSearch(''); }}>{compatible.map(n => <option key={n.id} value={n.id}>{t(`chainNetwork_${n.id}`)}</option>)}</select>
      {network.testnet && <p className="chain-testnet" role="status">{t('chainTestnet')}</p>}
      <p className="chain-address"><strong>{t('nativeAddress')}</strong><br/>{address}</p>
      <label htmlFor="asset-search">{t('chainSearch')}</label><Input id="asset-search" value={search} onChange={setSearch}/>
      {favoriteError && <p role="alert">{t('chainFavoriteFailed')}</p>}
      <NetworkAssets key={`${wallet.id}:${network.id}:${address}:${network.enabled}`} network={network} walletID={wallet.id} openAsset={openAsset} onDetail={asset => setParams({ wallet: wallet.id, network: network.id, ...(asset ? { asset } : {}) }, { replace: true })} address={address} quantities={quantities} search={search} stars={stars} favoriteDisabled={!favoritesReady || saving} toggle={toggle}/>
    </>}
  </>;
}
function NetworkAssets({ network, walletID, openAsset, onDetail, address, quantities, search, stars, favoriteDisabled, toggle }: {
  walletID: string; openAsset: string | null; onDetail: (asset: string | null) => void;
  network: ChainNetwork; address: string; quantities: typeof getQuantities; search: string; stars: string[]; favoriteDisabled: boolean; toggle: (id: string) => Promise<void>;
}) {
  const { t, i18n } = useTranslation();
  const [balances, setBalances] = useState<ChainAssetBalance[]>([]), [error, setError] = useState<unknown>(), [busy, setBusy] = useState(network.enabled), [revision, setRevision] = useState(0);
  useEffect(() => {
    if (!network.enabled) return;
    let active = true; const controller = new AbortController(); setBusy(true); setBalances([]); setError(undefined);
    void quantities(network, address, controller.signal).then(b => { if (active) setBalances(b); }, e => { if (active) setError(e); }).finally(() => { if (active) setBusy(false); });
    return () => { active = false; controller.abort(); };
  }, [network, address, quantities, revision]);
  const needle = search.trim().toLowerCase();
  const assets = network.assets.filter(a => `${a.symbol} ${a.contract} ${network.id} ${t(`chainNetwork_${network.id}`)}`.toLowerCase().includes(needle)).sort((a, b) => Number(stars.includes(b.id)) - Number(stars.includes(a.id)));
  return <>
    {!network.enabled && <p role="status">{t('chainDisabled')}</p>}
    {error !== undefined && <Failure error={error}/>}
    {busy && <p role="status">{t('chainLoading')}</p>}
    <Button disabled={busy || !network.enabled} onClick={() => setRevision(n => n + 1)}>{t('chainRefresh')}</Button>
    <p>{t('chainQuantityHint')}</p>
    {!assets.length && <p>{t('chainNoAssets')}</p>}
    <ul className="chain-list">{assets.map(a => {
      const balance = balances.find(b => b.assetId === a.id);
      const selection = { wallet: walletID, network: network.id, asset: a.id };
      return <li key={a.id} className="task-card" data-testid={`asset-${a.id}`}><div className="chain-row"><h2>{a.symbol}</h2><Button size="small" aria-pressed={stars.includes(a.id)} disabled={favoriteDisabled} onClick={() => { void toggle(a.id); }}>{t(stars.includes(a.id) ? 'chainUnfavorite' : 'chainFavorite', { symbol: a.symbol })}</Button></div>
        <p className="chain-quantity">{balance?.status === 'ok' ? balance.quantity : busy ? '…' : t('chainUnavailable')}</p>
        {balance?.errorCode === 'NETWORK_MISMATCH' && <p role="alert">{t('chainNetworkMismatch')}</p>}
        {a.origin === 'test_fixture' && <p>{t('chainFixture')}</p>}
        <details open={openAsset === a.id}><summary onClick={event => { event.preventDefault(); onDetail(openAsset === a.id ? null : a.id); }}>{t('chainDetails')}</summary><dl><dt>{t('nativeNetwork')}</dt><dd>{t(`chainNetwork_${network.id}`)}</dd><dt>{t('chainIdentity')}</dt><dd>{a.contract || t('chainNative')}</dd><dt>{t('chainDecimals')}</dt><dd>{a.decimals}</dd><dt>{t('chainUpdated')}</dt><dd>{balance ? new Date(balance.queriedAt).toLocaleString(i18n.resolvedLanguage) : '—'}</dd></dl>
          <div className="asset-actions">
            <Link to={assetRoute('/receive', selection)} state={{ from: assetRoute('/chain-assets', selection) }}>{t('receiveChain')}</Link>
            <Link to={assetRoute('/chain-transfer', selection)} state={{ from: assetRoute('/chain-assets', selection) }}>{t('transferChain')}</Link>
          </div></details>
      </li>;
    })}</ul>
  </>;
}
