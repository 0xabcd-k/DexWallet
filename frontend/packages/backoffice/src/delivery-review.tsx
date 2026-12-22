import { useEffect, useState } from 'react';
import { useSearchParams } from 'react-router';
import { Button, Popconfirm, Tag } from 'antd';
import { decodeData } from '@dexwallet/api-client';
import type { AdminDeliveryData, RetryAdminDeliveryData, RetryAdminDeliveryRequest } from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { Failure, useAuth } from './auth';
import { DeliveryAttempts } from './delivery-attempts';
import { utcTime } from './order-list';
import { BACKOFFICE_PAGE_SIZE, Paging } from './paging';
import { QueueBack } from './queue-focus';
import { Facts } from './review-facts';

const attemptTime = (ms: number) => ms ? utcTime(ms) : '—';

export function DeliveryReview() {
  const [params] = useSearchParams();
  const { session } = useAuth(), { t } = useTranslation();
  const event = params.get('eventIdx') ?? '';
  if (!/^0[0-9]{16,19}$/.test(event)) return <><QueueBack workOnly/><p role="alert">{t('workInvalid')}</p></>;
  return <DeliveryPage key={session.generation + ':' + event} event={event}/>;
}

function DeliveryPage({ event }: { event: string }) {
  const { client } = useAuth(), { t } = useTranslation();
  const path = '/deliveries/' + event;
  const [page, setPage] = useState(1), [revision, setRevision] = useState(0);
  const [row, setRow] = useState<AdminDeliveryData>(), [loadError, setLoadError] = useState<unknown>();
  const [reason, setReason] = useState(''), [busy, setBusy] = useState(false);
  const [retryError, setRetryError] = useState<unknown>(), [queued, setQueued] = useState(false);

  useEffect(() => {
    const c = new AbortController();
    void client.request(path + '?page=' + page, decodeData<AdminDeliveryData>, { signal: c.signal }).then(
      data => { if (!c.signal.aborted) setRow(data); },
      e => { if (!c.signal.aborted) setLoadError(e); });
    return () => c.abort();
  }, [client, path, page, revision]);

  function reload(next: number, accepted = false) {
    setRow(undefined); setLoadError(undefined); setRetryError(undefined);
    setReason(''); setPage(next); setQueued(accepted); setRevision(n => n + 1);
  }
  const ready = row?.retryStatus === 'ready' && row.eventIdx === event && reason.trim().length > 0 && !busy && retryError === undefined;
  async function retry() {
    if (!row || !ready) return;
    const body: RetryAdminDeliveryRequest = {
      expectedAttempts: row.attempts, expectedVersion: row.endpointVersion, reason: reason.trim(),
    };
    setBusy(true);
    try {
      await client.request(path + '/retry', decodeData<RetryAdminDeliveryData>, { method: 'POST', body });
      reload(1, true);
    } catch (e) { setRetryError(e); }
    finally { setBusy(false); }
  }

  return <section className="merchant-dashboard delivery-review">
    <header className="md-bar">
      <div><QueueBack workOnly/><h1>{t('drTitle')}</h1></div>
      <Button disabled={busy || (!row && loadError === undefined)} onClick={() => reload(1)}>{t('opRefresh')}</Button>
    </header>
    {queued && <p role="status">{t('drQueued')}</p>}
    {loadError !== undefined ? <Failure error={loadError}/> : !row ? <p role="status">{t('common:loading')}</p> :
      <div className="pr-grid">
        <article>
          <h2>{t('prOrder')}</h2>
          <Facts rows={[
            [t('prMerchant'), row.merchantName], [t('whMerchant'), row.merchantIdx],
            [t('orNo'), row.orderNo], [t('drOrder'), row.orderIdx], [t('drPayment'), row.paymentIdx],
            [t('drRefund'), row.refundIdx], [t('drAmount'), row.amountUsd + ' USD'],
          ]}/>
        </article>
        <article>
          <div className="md-bar">
            <h2>{t(row.refundIdx ? 'omRefundNotice' : 'omPaymentNotice')}</h2>
            <Tag color={row.state === 'attention' ? 'orange' : row.state === 'delivered' ? 'green' : 'blue'}>{t('wh_' + row.state)}</Tag>
          </div>
          <Facts rows={[
            [t('whEvent'), row.eventIdx], [t('whType'), row.eventType + ' · v' + row.eventVersion],
            [t('whCreated'), utcTime(row.createdAt)], [t('whAttempts'), String(row.attempts)],
            [t('whVersion'), String(row.endpointVersion)], [t('drCurrent'), String(row.currentVersion)],
            [t(row.state === 'sending' ? 'drLease' : 'whDue'), row.dueAt ? utcTime(row.dueAt) : undefined],
          ]}/>
        </article>
        <article className="pr-wide">
          <h2>{t('whHistory')}</h2>
          <DeliveryAttempts rows={row.history} date={attemptTime}/>
          <Paging page={page} count={row.history.length} hasMore={page * BACKOFFICE_PAGE_SIZE < row.attempts} busy={busy} onPage={next => reload(next)}/>
        </article>
        {row.state === 'attention' && <article className="pr-wide">
          <h2>{t('whRetry')}</h2>
          <p>{t('dr_' + row.retryStatus)}</p>
          {row.retryStatus === 'ready' && <form onSubmit={e => e.preventDefault()}>
            <label className="pr-wide">{t('boReason')}
              <textarea rows={2} required maxLength={512} disabled={busy} value={reason} onChange={e => setReason(e.target.value)}/>
            </label>
            <Popconfirm title={t('drConfirm', { event: row.eventIdx, version: row.endpointVersion })}
              okText={t('boConfirm')} cancelText={t('boCancel')} onConfirm={retry} disabled={!ready}>
              <Button type="primary" disabled={!ready} loading={busy}>{t('whRetry')}</Button>
            </Popconfirm>
          </form>}
          {retryError !== undefined && <><Failure error={retryError}/><p>{t('drRefresh')}</p></>}
        </article>}
      </div>}
  </section>;
}
