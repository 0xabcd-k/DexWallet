import { useEffect, useRef, useState } from 'react';
import { Button } from 'antd-mobile';
import { decodeData } from '@dexwallet/api-client';
import type { MerchantCheckoutData } from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { userRequest } from '../../api/account';
import { Failure } from '../../auth/context';
import { openExternalLink } from '../transfers/app-download';

function destination(raw: string) {
  try {
    const url = new URL(raw);
    if (url.protocol === 'https:' && !url.username && !url.password && !url.port &&
        !url.search && !url.hash && (raw === url.origin || raw === url.origin + url.pathname)) return url;
  } catch { /* No link for a malformed receipt. */ }
}

export function CheckoutReturn({ row, code }: { row: MerchantCheckoutData; code: string }) {
  const { t } = useTranslation();
  const [state, setState] = useState<'idle' | 'checking' | 'changed' | 'verified'>('idle');
  const [error, setError] = useState<unknown>();
  const pending = useRef<AbortController | null>(null);
  useEffect(() => () => pending.current?.abort(), []);
  const target = row.returnUrl && destination(row.returnUrl);
  if (!target || row.state !== 'paid' || !row.paymentIdx) return null;

  async function check() {
    if (pending.current) return;
    const request = pending.current = new AbortController();
    setState('checking'); setError(undefined);
    try {
      const next = await userRequest('/v1/user/merchant-checkout', decodeData<MerchantCheckoutData>,
        { method: 'POST', body: { code }, signal: request.signal });
      if (request.signal.aborted) return;
      const same = next.state === 'paid' && next.idx === row.idx && next.shareToken === row.shareToken &&
        next.paymentIdx === row.paymentIdx && next.amountUsd === row.amountUsd && next.returnUrl === row.returnUrl;
      setState(same ? 'verified' : 'changed');
    } catch (e) {
      if (!request.signal.aborted) { setError(e); setState('idle'); }
    } finally { pending.current = null; }
  }
  return <div className="checkout-return">
    {error !== undefined && <Failure error={error}/>}
    {state === 'changed' ? <p role="status">{t('orderReturnChanged')}</p> :
      state === 'verified' ? <>
        <p>{t('orderLeaving')}</p>
        <a href={row.returnUrl} target="_blank" rel="noopener noreferrer" referrerPolicy="no-referrer"
          onClick={e => { openExternalLink(e); setState('idle'); }}>{t('orderContinue', { host: target.hostname })}</a>
        <Button fill="none" onClick={() => setState('idle')}>{t('cancel')}</Button>
      </> : <Button block color="primary" loading={state === 'checking'} onClick={() => void check()}>
        {t('orderReturn')} · {target.hostname}
      </Button>}
  </div>;
}
