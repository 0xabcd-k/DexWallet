import { useEffect, useState, type ReactNode } from 'react';
import { Link, useLocation } from 'react-router';
import { Button } from 'antd-mobile';
import { useTranslation } from '@dexwallet/i18n';
import type { ChainNetwork } from '@dexwallet/api-contract/platform';
import { Failure } from '../../auth/context';
import { getCatalog } from '../../app/native/chain-assets/api';
import { selectionAvailable, type AssetSelection } from '../../app/native/chain-assets/selection';
import type { useViewingWallets } from '../../app/native/chain-assets/use-wallets';
export function useChainCatalog(catalog = getCatalog) {
  const [networks, setNetworks] = useState<ChainNetwork[]>([]), [loading, setLoading] = useState(true), [error, setError] = useState<unknown>();
  const [revision, setRevision] = useState(0);
  useEffect(() => {
    let active = true; const controller = new AbortController(); setLoading(true); setError(undefined);
    void catalog(controller.signal).then(n => { if (active) setNetworks(n); }, e => { if (active) setError(e); }).finally(() => { if (active) setLoading(false); });
    return () => { active = false; controller.abort(); };
  }, [catalog, revision]);
  return { networks, loading, error, retry: () => setRevision(n => n + 1) };
}
// Explicit asset links must never resolve against a temporary default wallet during restore.
export function AssetActionBoundary({ selection, source, catalog, fallback, children }: {
  selection: AssetSelection | null | undefined; source: ReturnType<typeof useViewingWallets>;
  catalog: ReturnType<typeof useChainCatalog>; fallback?: ReactNode; children: ReactNode;
}) {
  const { t } = useTranslation();
  const { pathname } = useLocation();
  if (selection && (source.loading || catalog.loading)) return <>{fallback}</>;
  if (selection === null || (selection && !selectionAvailable(selection, source.wallets, catalog.networks))) {
    if (selection && (catalog.error !== undefined || source.error !== undefined || source.connectionError)) return <>{fallback}</>;
    return <>{fallback}<p role="alert">{t(selection === null ? 'invalidReceiveLink' : 'chainSelectionUnavailable')}</p>
      <Link to={pathname === '/receive' ? '/receive?tab=chain' : '/chain-transfer'} replace>{t('chainChooseAgain')}</Link></>;
  }
  return <>{children}</>;
}
export function WalletSourceStatus({ source, returnTo }: { source: ReturnType<typeof useViewingWallets>; returnTo?: string }) {
  const { t } = useTranslation();
  return <>
    {source.loading && <p role="status">{t('common:loading')}</p>}
    {source.error !== undefined && <Failure error={source.error}/>}
    {source.connectionError && <p role="alert">{t('nativeConnectionFailed')}</p>}
    {!source.loading && !source.wallets.length && <p>{t('chainNoWallet')}</p>}
    <p><Link to="/local-wallets" state={{ from: returnTo }}>{t('localWallets')}</Link>{' · '}<Link to="/wallet-connections" state={{ from: returnTo }}>{t('nativeWallets')}</Link></p>
    <Button onClick={source.refresh}>{t('localRefresh')}</Button>
  </>;
}
