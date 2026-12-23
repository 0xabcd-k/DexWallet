import { useEffect, useState } from 'react';
import { Link } from 'react-router';
import { decodeData } from '@dexwallet/api-client';
import type { AdminChannel, AdminChannelHealthData, AdminChannelPoll } from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { Failure, useAuth } from './auth';
import { utcTime } from './order-list';
import { paymentReviewPath } from './queue-focus';

const refreshSeconds = 30;
const pollAlert = (p: AdminChannelPoll) => p.state === 'failed' || p.state === 'stalled';
const needsAttention = (row: AdminChannel) =>
  row.dueCount > 0 || row.polls.some(pollAlert) || row.rates.some(r => r.state !== 'current');

function Channel({ row, workQuery }: { row: AdminChannel; workQuery: string }) {
  const { t } = useTranslation();
  const link = row.orderIdx && paymentReviewPath(row.orderIdx, row.quoteIdx, row.eventIdx);
  const nile = row.networkId === 'tron-nile';
  return <article data-attention={needsAttention(row)}>
    <h3>{t('chNetwork_' + row.networkId)}</h3>
    <small>{t(row.endpointConfigured ? 'chConfigured' : 'chUnconfigured')}</small>
    <div>
      <strong>{t('chPrices')}</strong>
      {!row.rates.length && <small>{t('chNotSet')}</small>}
      {row.rates.map(rate => <div key={rate.symbol} data-issue={rate.state !== 'current'}>
        {rate.symbol} · {t('chRate_' + rate.state)}
      </div>)}
    </div>
    <div>
      <strong>{t('chListener')}</strong>
      {!row.polls.length && <small>{t('chDisabled')}</small>}
      {row.polls.map(p => <div key={p.task + (p.asset ?? '')}>
        <div data-issue={pollAlert(p)}>{p.asset} {t('chTask_' + p.task)} · {t('chPoll_' + p.state)}</div>
        {p.lastSuccessAt && <small>{t('chSuccess', { time: utcTime(p.lastSuccessAt) })}</small>}
        {p.lastFailureAt && <small>{t('chFailure', { time: utcTime(p.lastFailureAt) })}</small>}
      </div>)}
    </div>
    <div>
      <strong>{t('chReview')}</strong>
      {row.dueCount > 0 ? <>
        <div data-issue="true">{t('chDue', { total: row.dueCount })}</div>
        {row.oldestDueAt && <small>{t('chOldest', { time: utcTime(row.oldestDueAt) })}</small>}
        {link && <Link to={link} state={{ workQuery }}>{t(row.eventIdx ? 'chReturn' : 'chPayment')}</Link>}
      </> : <small>{t(nile ? 'chPreview' : 'chClear')}</small>}
    </div>
  </article>;
}

export function ChannelHealth({ revision, workQuery }: { revision: number; workQuery: string }) {
  const { t } = useTranslation(), { client, session } = useAuth();
  const [data, setData] = useState<AdminChannelHealthData>();
  const [error, setError] = useState<unknown>();
  const [expanded, setExpanded] = useState(false);
  useEffect(() => {
    const c = new AbortController();
    let timer: number | undefined;
    let busy = false;
    async function refresh() {
      if (document.hidden || busy) return;
      window.clearTimeout(timer);
      busy = true;
      try {
        const snapshot = await client.request('/channel-health', decodeData<AdminChannelHealthData>, { signal: c.signal });
        if (!c.signal.aborted) { setData(snapshot); setError(undefined); }
      } catch (e) {
        if (!c.signal.aborted) { setData(undefined); setError(e); }
      } finally {
        busy = false;
        if (!c.signal.aborted) timer = window.setTimeout(refresh, refreshSeconds * 1000);
      }
    }
    setData(undefined);
    setError(undefined);
    void refresh();
    document.addEventListener('visibilitychange', refresh);
    return () => {
      c.abort();
      window.clearTimeout(timer);
      document.removeEventListener('visibilitychange', refresh);
    };
  }, [client, session.generation, revision]);
  const alerts = data?.channels.filter(needsAttention).map(row => t('chNetwork_' + row.networkId)) ?? [];
  return <section className="channel-health" aria-label={t('chTitle')}>
    <div className="md-bar">
      <h2>{t('chTitle')}</h2>
      {data && <button type="button" aria-expanded={expanded} onClick={() => setExpanded(!expanded)}>
        {t(expanded ? 'chCollapse' : 'chExpand')}
      </button>}
    </div>
    {error !== undefined ? <><p>{t('chUnavailable')}</p><Failure error={error}/></> :
      !data ? <small role="status">{t('common:loading')}</small> : <>
      {alerts.length > 0 && <div className="ch-alert" role="alert">{t('chAttention', { networks: alerts.join(' / ') })}</div>}
      <div className="md-meta">
        {t('mdUpdated', { time: utcTime(data.asOf) })}
        <span>{t('chSource_' + data.rateSource)}</span>
        <span>{t('chInterval', { seconds: refreshSeconds })}</span>
      </div>
      {expanded && <>
        <div className="ch-grid">{data.channels.map(row =>
          <Channel key={row.networkId} row={row} workQuery={workQuery}/>)}</div>
        <p>{t('chHelp')}</p>
      </>}
    </>}
  </section>;
}
