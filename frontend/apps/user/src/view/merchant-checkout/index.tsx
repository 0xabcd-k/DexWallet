import { useEffect, useState } from 'react';
import { Button } from 'antd-mobile';
import { Link, useLocation, useParams } from 'react-router';
import { decodeData } from '@dexwallet/api-client';
import type { MerchantCheckoutData } from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { userRequest } from '../../api/account';
import { Failure, useAuth } from '../../auth/context';
import { appDownloadPath } from '../transfers/app-download';

export default function MerchantCheckout() {
  const { token } = useParams(), location = useLocation(), { t } = useTranslation(), { launch, session } = useAuth();
  const scanned: unknown = location.state?.orderCode;
  const code = typeof scanned === 'string' ? scanned : token;
  const [row, setRow] = useState<MerchantCheckoutData>(), [error, setError] = useState<unknown>(), [refresh, setRefresh] = useState(0);
  useEffect(() => {
    const c = new AbortController();
    setRow(undefined); setError(undefined);
    void userRequest('/v1/user/merchant-checkout', decodeData<MerchantCheckoutData>, { method: 'POST', body: { code }, signal: c.signal }).then(
      v => { if (!c.signal.aborted) { if (v.shareToken === token) setRow(v); else setError(new Error('Order link mismatch')); } },
      e => { if (!c.signal.aborted) setError(e); });
    return () => c.abort();
  }, [code, token, refresh, session.generation]);
  useEffect(() => {
    if (row?.state !== 'open') return;
    const id = setTimeout(() => setRefresh(n => n + 1), Math.max(1000, row.expiresAt - Date.now() + 1));
    return () => clearTimeout(id);
  }, [row]);
  const mini = !import.meta.env.NATIVE_APP && launch.mode === 'telegram';
  return <section className="transfer-page"><h1>{t('orderCheckout')}</h1>
    {error !== undefined ? <Failure error={error}/> : row?.shareToken === token && row ? <>
      <h2>{row.title}</h2><p>{t('orderMerchant')} · {row.merchantName}</p>
      <strong>{row.amountUsd} USD</strong><p>{t('order_' + row.state)}</p>
      <p>{t('orderDeadline')} · {new Date(row.expiresAt).toLocaleString()}</p>
      {row.state === 'open' && <>
        {row.methods.filter(v => !mini || v === 'balance').map(v => <p key={v}>{t('order_' + v)}</p>)}
        {mini && row.methods.some(v => v !== 'balance') && <Link to={appDownloadPath}>{t('sendChainInApp')}</Link>}
        <p>{t('orderReadOnly')}</p>
      </>}
    </> : <p role="status">{t('common:loading')}</p>}
    <Button onClick={() => setRefresh(n => n + 1)}>{t('common:retry')}</Button>
  </section>;
}
