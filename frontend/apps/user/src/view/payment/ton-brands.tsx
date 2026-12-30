import { useEffect, useRef, useState } from 'react';
import { AppLauncher } from '@capacitor/app-launcher';
import type { WalletInfoRemote } from '@tonconnect/sdk';
import { useTranslation } from '@dexwallet/i18n';
import { createPreviewConnection, type TonConnection } from '../../app/native/ton';
import type { PaymentWallet } from './wallet';

const connectionTimeout = 90_000;

export function TonBrands({ network, connected }: { network: string; connected: (wallet: PaymentWallet) => void }) {
  const { t } = useTranslation();
  const [brands, setBrands] = useState<WalletInfoRemote[]>(), [revision, setRevision] = useState(0);
  const [query, setQuery] = useState(''), [waiting, setWaiting] = useState<WalletInfoRemote>();
  const [error, setError] = useState('');
  const attempt = useRef<TonConnection>();
  useEffect(() => {
    let active = true;
    let catalog: TonConnection | undefined;
    const fail = () => { if (active) setError('nativeConnectionFailed'); };
    try {
      catalog = createPreviewConnection(import.meta.env.TON_MANIFEST_URL!);
      void catalog.wallets().then(list => {
        if (active) setBrands(list.filter(w => w.platforms.includes('android')));
      }).catch(fail);
    } catch { fail(); }
    return () => { active = false; catalog?.dispose(); attempt.current?.dispose(); attempt.current = undefined; };
  }, [revision]);

  function cancel(reason = '') {
    attempt.current?.dispose(); attempt.current = undefined;
    setWaiting(undefined); setError(reason);
  }
  useEffect(() => {
    if (!waiting) return;
    const timer = setTimeout(() => cancel('reviewTimeout'), connectionTimeout);
    return () => clearTimeout(timer);
  }, [waiting]);

  async function connect(brand: WalletInfoRemote) {
    if (attempt.current) return;
    setError(''); setWaiting(brand);
    let connection: TonConnection | undefined;
    try {
      const preview = createPreviewConnection(import.meta.env.TON_MANIFEST_URL!);
      connection = preview;
      attempt.current = preview;
      const stop = preview.subscribe(() => {
        if (attempt.current !== preview) return;
        const { wallet, error } = preview.getSnapshot();
        if (error) return cancel('nativeConnectionFailed');
        if (!wallet) return;
        const { chain, address } = wallet.account;
        if (chain !== (network === 'ton-testnet' ? '-3' : '-239') || wallet.device.appName !== brand.appName ||
          !/^0:[a-fA-F0-9]{64}$/.test(address)) return cancel('reviewWrongWallet');
        stop();
        attempt.current = undefined;
        connected({ id: `external:${network}:${address}`, name: brand.name, address, source: 'external', connection: preview });
      });
      const url = await preview.connect(brand);
      if (attempt.current !== preview) return;
      const opened = await AppLauncher.openUrl({ url });
      if (!opened.completed && attempt.current === preview) cancel('reviewLaunchFailed');
    } catch {
      if (attempt.current === connection) cancel(connection ? 'reviewLaunchFailed' : 'nativeConnectionFailed');
    }
  }
  if (waiting) return <>
    <h2>{waiting.name}</h2><p role="status">{t('nativeWaiting')}</p>
    <button type="button" className="review-link" onClick={() => cancel()}>{t('nativeCancel')}</button>
  </>;
  const results = brands?.filter(b => `${b.name} ${b.appName}`.toLowerCase().includes(query.trim().toLowerCase()));
  return <>
    {error && <p role="alert">{t(error)}</p>}
    {brands ? <>
      <input type="search" value={query} aria-label={t('nativeSearch')} placeholder={t('nativeSearch')} onChange={e => setQuery(e.target.value)}/>
      {results?.map(brand => <div className="source-brand" key={brand.appName}>
        <button type="button" onClick={() => void connect(brand)}>
          {brand.imageUrl.startsWith('https://') && <img src={brand.imageUrl} referrerPolicy="no-referrer" alt=""/>}{brand.name}
        </button>
        {brand.aboutUrl.startsWith('https://') && <a href={brand.aboutUrl} target="_blank" rel="noopener noreferrer">{t('reviewWebsite')}</a>}
      </div>)}
      {!results?.length && <p>{t('chainNoCompatibleWallet')}</p>}
    </> : !error && <p role="status">{t('common:loading')}</p>}
    {!brands?.length && error && <button type="button" className="review-link" onClick={() => { setError(''); setRevision(n => n + 1); }}>{t('common:retry')}</button>}
    <p className="review-note">{t('reviewConnectionOnly')}</p>
  </>;
}
