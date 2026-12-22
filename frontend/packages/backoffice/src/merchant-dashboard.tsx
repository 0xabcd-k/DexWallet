import { useEffect, useState } from 'react';
import { Link } from 'react-router';
import { Button } from 'antd';
import { decodeData } from '@dexwallet/api-client';
import type { MerchantDashboardData } from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { Failure, useAuth } from './auth';
import { OrderTable, orderQuery, utcTime, type OrderView } from './order-list';

const icons = {
  open: 'M4 5h16v16l-4-2-4 2-4-2-4 2ZM8 10h8M8 14h5',
  processing: 'M21 12a9 9 0 1 1-9-9m0 4v5l3 2m1-10 1 .5m2.5 2.5.5 1',
  refunding: 'M4 9h11a6 6 0 0 1 0 12H9M9 4 4 9l5 5',
  attention: 'M21 12a9 9 0 1 1-18 0 9 9 0 0 1 18 0ZM12 7v6m0 3.5v.2',
  refresh: 'M20 11a8 8 0 1 0-2 7m2-13v6h-6',
  arrow: 'M5 12h14m-6-6 6 6-6 6',
  plus: 'M5 12h14M12 5v14',
};

function Icon({ name }: { name: keyof typeof icons }) {
  return <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor"
    strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d={icons[name]}/></svg>;
}

// The server supplies exact decimal strings, including amounts beyond safe JS integers.
function usd(value: string) {
  const [units, cents] = value.split('.');
  return <>{units?.replace(/\B(?=(\d{3})+(?!\d))/g, ',')}.{cents} <small>USD</small></>;
}

function Metrics({ data }: { data: MerchantDashboardData }) {
  const { t } = useTranslation();
  const metrics = [
    ['open', data.openCount], ['processing', data.processingCount],
    ['refunding', data.refundingCount], ['attention', data.attentionCount],
  ] as const;
  return <>
    <div className="md-totals">
      <Link className="md-total md-funds" to="/settlements">
        <span>{t('stAvailable')} <Icon name="arrow"/></span>
        <strong>{usd(data.availableUsd)}</strong>
        <div><span>{t('stRefund')} {usd(data.refundHeldUsd)}</span><span>{t('stHeld')} {usd(data.settlementHeldUsd)}</span></div>
      </Link>
      <Link className="md-total" to={'/orders' + orderQuery('today')}>
        <span>{t('md_today')} <Icon name="arrow"/></span>
        <strong>{usd(data.todayPaidUsd)}</strong>
        <div><b>{t('mdPaidCount', { total: data.todayPaidCount })}</b><span>{t('mdGross')}</span></div>
      </Link>
    </div>
    <div className="md-metrics">
      {metrics.map(([view, count]) =>
        <Link key={view} to={'/orders' + orderQuery(view)} data-kind={view} data-empty={!count}>
          <span><Icon name={view}/>{t('md_' + view)}</span>
          <strong>{count}</strong>
          {view === 'refunding' && <small>{t('mdOriginal')} {usd(data.refundingUsd)}</small>}
        </Link>)}
    </div>
  </>;
}

function RecentOrders({ hasAttention }: { hasAttention: boolean }) {
  const { t } = useTranslation();
  const [view, setView] = useState<OrderView>(hasAttention ? 'attention' : 'all');
  return <section className="md-orders">
    <div className="md-bar">
      <div className="md-tabs">
        {(['all', 'attention'] as const).map(v => <button key={v} aria-pressed={v === view}
          onClick={() => setView(v)}>{t(v === 'all' ? 'mdRecent' : 'md_attention')}</button>)}
      </div>
      <Link to={'/orders' + orderQuery(view)}>{t('mdMore')} <Icon name="arrow"/></Link>
    </div>
    {view === 'attention' && <p>{t('mdAttentionHint')}</p>}
    <OrderTable view={view} page={1} refresh={0}/>
  </section>;
}

export function MerchantDashboard() {
  const { t } = useTranslation(), { client, session } = useAuth();
  const [data, setData] = useState<MerchantDashboardData>(), [error, setError] = useState<unknown>();
  const [refresh, setRefresh] = useState(0);
  useEffect(() => {
    const c = new AbortController();
    setData(undefined); setError(undefined);
    void client.request('/dashboard', decodeData<MerchantDashboardData>, { signal: c.signal }).then(
      v => { if (!c.signal.aborted) setData(v); }, e => { if (!c.signal.aborted) setError(e); });
    return () => c.abort();
  }, [client, session.generation, refresh]);
  const active = data?.state === 'active', paused = data?.state === 'paused';
  return <section className="merchant-dashboard">
    <header className="md-bar">
      <div>
        <h1>{data?.displayName || t('overview')}{(active || paused) &&
          <span data-paused={paused}>{t('mo_' + data.state)}</span>}</h1>
        <div className="md-meta">
          {data && <Link to="/onboarding">{t('moTitle')}</Link>}
          {data && data.asOf > 0 && <span>{t('mdUpdated', { time: utcTime(data.asOf) })}</span>}
        </div>
      </div>
      <div className="md-actions">
        <Button icon={<Icon name="refresh"/>} disabled={!data && error === undefined}
          onClick={() => setRefresh(n => n + 1)}>{t('opRefresh')}</Button>
        {active && <Link to="/orders/new"><Icon name="plus"/>{t('orCreate')}</Link>}
      </div>
    </header>
    {error !== undefined ? <Failure error={error}/> : !data ? <p role="status">{t('common:loading')}</p> :
      !(active || paused) ? <section className="md-empty">
        <h2>{t('mo_' + data.state)}</h2>
        {data.reason && <p>{data.reason}</p>}
        <Link to="/onboarding">{t('mdProfile')} <Icon name="arrow"/></Link>
      </section> : <>
        {paused && <div className="md-paused" role="status">{t('mdPaused')} {data.reason}</div>}
        <Metrics data={data}/>
        {data.orderCount ? <RecentOrders hasAttention={data.attentionCount > 0}/> :
          <section className="md-empty"><Icon name="open"/><h2>{t('orEmpty')}</h2>
            {active && <p>{t('mdFirst')}</p>}
          </section>}
      </>}
  </section>;
}
