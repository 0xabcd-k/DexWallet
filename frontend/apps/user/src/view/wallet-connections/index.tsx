import { Link, useLocation } from 'react-router';
import { useEffect, useRef, useState, useSyncExternalStore } from 'react';
import { Button } from 'antd-mobile';
import { AppLauncher } from '@capacitor/app-launcher';
import type { WalletInfoRemote } from '@tonconnect/sdk';
import { useTranslation } from '@dexwallet/i18n';
import { RequireAuth, useAuth } from '../../auth/context';
import { createTonConnection, type TonConnection } from '../../app/native/ton';
import { WalletScreen } from '../local-wallets/screen';
import './style.less';
export default function WalletConnections() {
  const auth = useAuth();
  return <RequireAuth><ConnectionPage key={auth.session.credential?.idx} userIdx={auth.session.credential?.idx ?? ''}/></RequireAuth>;
}
function ConnectionPage({ userIdx }: { userIdx: string }) {
  const { t } = useTranslation();
  const [connection, setConnection] = useState<TonConnection>();
  const [error, setError] = useState<unknown>();
  useEffect(() => {
    if (!import.meta.env.TON_MANIFEST_URL) return;
    let c: TonConnection;
    try { c = createTonConnection(userIdx, import.meta.env.TON_MANIFEST_URL); setConnection(c); }
    catch (e) { setError(e); return; }
    return () => c.dispose();
  }, [userIdx]);
  if (connection) return <ConnectedWallet connection={connection}/>;
  return <WalletScreen title={t('externalTitle')}>
    <p role={error ? 'alert' : 'status'}>{t(error ? 'nativeConnectionFailed' : import.meta.env.TON_MANIFEST_URL ? 'nativeRestoring' : 'nativeWalletUnavailable')}</p>
  </WalletScreen>;
}

interface Attempt { provider: WalletInfoRemote; url?: string; failed?: boolean }

export function ConnectedWallet({ connection, launcher = AppLauncher }: {
  connection: TonConnection; launcher?: Pick<typeof AppLauncher, 'openUrl'>;
}) {
  const { t } = useTranslation();
  const location = useLocation();
  const state = useSyncExternalStore(connection.subscribe, connection.getSnapshot);
  const [wallets, setWallets] = useState<WalletInfoRemote[]>();
  const [search, setSearch] = useState('');
  const [busy, setBusy] = useState(false);
  const [attempt, setAttempt] = useState<Attempt>();
  const [checked, setChecked] = useState(false);
  const [lastApp, setLastApp] = useState<string>();
  const [choosing, setChoosing] = useState(false);
  const [error, setError] = useState(false);
  const [revision, setRevision] = useState(0);
  const active = useRef(true);
  useEffect(() => {
    active.current = true;
    return () => { active.current = false; };
  }, []);
  useEffect(() => {
    let current = true;
    void connection.wallets().then(list => {
      if (current) setWallets(list);
    }).catch(() => { if (current) setError(true); });
    return () => { current = false; };
  }, [connection, revision]);

  useEffect(() => {
    if (state.wallet) {
      setLastApp(state.wallet.device.appName);
      setAttempt(undefined); setChoosing(false); setError(false);
    }
  }, [state.wallet]);

  async function launch(provider: WalletInfoRemote, previousUrl?: string) {
    if (busy) return;
    setBusy(true); setError(false); setChecked(false);
    setAttempt({ provider }); setChoosing(false);
    let url = previousUrl;
    try {
      url ??= await connection.connect(provider);
      if (!active.current || !connection.getSnapshot().connecting) return;
      setAttempt({ provider, url });
      const result = await launcher.openUrl({ url });
      if (!result.completed) throw new Error('Wallet launch failed');
    } catch {
      if (!active.current || connection.getSnapshot().wallet) return;
      setAttempt({ provider, failed: true });
      if (!url) setError(true);
      if (connection.getSnapshot().connecting) {
        try { await connection.cancel(); } catch { setError(true); }
      }
    } finally { if (active.current) setBusy(false); }
  }
  async function chooseOther() {
    if (busy) return;
    setBusy(true);
    try {
      if (connection.getSnapshot().connecting) await connection.cancel();
      setAttempt(undefined); setChoosing(true); setSearch(''); setError(false);
    } catch { setError(true); }
    finally { setBusy(false); }
  }
  async function disconnect() {
    if (busy) return;
    setBusy(true); setError(false);
    try { await connection.disconnect(); setLastApp(undefined); setChoosing(false); setSearch(''); }
    catch { setError(true); }
    finally { setBusy(false); }
  }

  const status = state.wallet;
  const previous = wallets?.find(w => w.appName === lastApp);
  const failed = error || state.error !== undefined;
  const other = <Button disabled={busy} onClick={() => void chooseOther()}>{t('externalOther')}</Button>;
  const warning = <p className="wallet-reminder" role="alert">{t('nativeConnectionFailed')}</p>;
  const title = t('externalTitle');
  const assets = <Link to="/chain-assets" state={{ from: '/wallet-connections', connectionSource: location.state }}>{t('chainAssets')}</Link>;
  if (state.restoring) return <WalletScreen title={title}><p role="status">{t('nativeRestoring')}</p></WalletScreen>;
  if (attempt && (!status || busy)) {
    const { provider, url } = attempt;
    const waiting = !attempt.failed && (busy || state.connecting);
    return <WalletScreen title={t('externalConnect')} busy={busy} back={() => void chooseOther()}>
      <section className="wallet-stack wallet-connections">
        <small>TON · <bdi>{provider.name}</bdi></small>
        <h2>{t(waiting ? 'externalApprove' : failed ? 'externalRetryTitle' : 'externalFailed', { name: provider.name })}</h2>
        {waiting ? <>
          <p>{t('nativeWaiting')}</p>
          <p className="wallet-reminder" role="status">{t(checked ? 'stillWaiting' : 'externalWaiting')}</p>
        </> : <>
          {failed ? warning : <p role="alert">{t('nativeLaunchFailed')}</p>}
          {provider.aboutUrl?.startsWith('https://')
            ? <a href={provider.aboutUrl} target="_blank" rel="noopener noreferrer">{t('reviewWebsite')} · {provider.name}</a>
            : <small>{t('externalWebsiteMissing')}</small>}
        </>}
        <Button color="primary" disabled={busy} onClick={() => void launch(provider, waiting ? url : undefined)}>
          {t('externalReopen', { name: provider.name })}
        </Button>
        {waiting && <Button disabled={busy} onClick={() => setChecked(connection.getSnapshot().connecting)}>{t('externalCheck')}</Button>}
        {other}
        <small>{t('nativeConnectionScope')}</small>
      </section>
    </WalletScreen>;
  }
  if (status && !choosing) {
    const app = status.device.appName;
    const name = wallets?.find(w => w.appName === app)?.name ?? app;
    const network = status.account.chain;
    return <WalletScreen title={title}>
      <section className="wallet-stack wallet-connections">
        <small>{t('externalState')}</small>
        <h2>{t('externalConnected', { name })}</h2>
        <p>{network === '-3' ? t('nativeTestnet') : network === '-239' ? t('nativeMainnet') : network}</p>
        <div className="wallet-panel" dir="ltr">{status.account.address}</div>
        {failed && warning}
        <Button disabled={busy} onClick={() => void disconnect()}>{t('nativeDisconnect')}</Button>
        <small>{t('externalHistory')}</small>
        {other}
        {assets}
      </section>
    </WalletScreen>;
  }
  if (!choosing && lastApp) return <WalletScreen title={title}>
    <section className="wallet-stack wallet-connections">
      <small>{t('externalLost')} · <bdi>{previous?.name ?? lastApp}</bdi></small>
      <h2>{t('externalReconnect')}</h2><p>{t('externalExpired')}</p>
      {previous && <Button color="primary" disabled={busy} onClick={() => void launch(previous)}>{t('externalReconnect')}</Button>}
      {other}
    </section>
  </WalletScreen>;
  const results = wallets?.filter(w => `${w.name} ${w.appName}`.toLowerCase().includes(search.trim().toLowerCase()));
  return <WalletScreen title={title} back={choosing && status ? () => setChoosing(false) : undefined}>
    <section className="wallet-stack wallet-connections">
      <small>{t('externalTon')}</small>
      {status && <p className="wallet-reminder">{t('externalSwitchHint')}</p>}
      {failed && warning}
      {!!wallets?.length && <input type="search" aria-label={t('nativeSearch')} placeholder={t('nativeSearch')}
        value={search} onChange={e => setSearch(e.target.value)}/>}
      {!wallets && !failed && <p role="status">{t('common:loading')}</p>}
      {results && !results.length && <p role="status">{t('chainNoCompatibleWallet')}</p>}
      <div className="wallet-stack provider-list">
        {results?.map(provider => <Button key={provider.appName} disabled={busy || state.connecting} onClick={() => void launch(provider)}>
          {provider.imageUrl?.startsWith('https://') && <img alt="" src={provider.imageUrl} referrerPolicy="no-referrer"/>}
          <bdi>{provider.name}</bdi>
        </Button>)}
      </div>
      <p className="wallet-reminder">{t('externalIntro')}</p>
      <small>{t('nativeConnectionScope')}</small>
      <Button disabled={busy} onClick={() => { setError(false); setRevision(n => n + 1); }}>{t('nativeRefresh')}</Button>
      {assets}
    </section>
  </WalletScreen>;
}
