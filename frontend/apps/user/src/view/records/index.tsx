import { useEffect, useState } from 'react';
import { Link, useSearchParams } from 'react-router';
import { Button } from 'antd-mobile';
import { useTranslation } from '@dexwallet/i18n';
import type { AccountEntriesData } from '@dexwallet/api-contract/platform';
import { AccountKind } from '../../api/balances';
import { getEntries, ENTRY_PAGE_SIZE, type StatementQuery } from '../../api/entries';
import { Failure, useAuth } from '../../auth/context';
import { matchesLocal, readFilters, RecordFilters } from './filters';
import { BusinessHistory, RecordNavigation } from './business-history';
import { PendingPayment } from './pending-transfer';
import { kindNames, StatementRows } from './rows';
import { useRecordReturn } from './visit';
import './style.less';

const recentLimit = 3;

export default function Records({ usdOnly = false }: { usdOnly?: boolean }) {
  const auth = useAuth();
  const { t } = useTranslation();
  const [search, setSearch] = useSearchParams();
  const selected = usdOnly ? AccountKind.usd : search.get('kind') ?? '';
  const kind = Object.hasOwn(kindNames, selected) ? selected : '';
  const filters = readFilters(search);
  const [revision, setRevision] = useState(0);
  function change(values: Record<string, string>) {
    const next = new URLSearchParams(search);
    for (const [key, value] of Object.entries(values)) {
      if (value) next.set(key, value);
      else next.delete(key);
    }
    setSearch(next, { replace: true });
  }
  function clear() {
    setSearch(usdOnly ? { kind: AccountKind.usd } : {}, { replace: true });
  }
  if (!auth.session.credential) return <div className="balance-sign-in"><p>{t('signInRecords')}</p>
    <Link to={`/login?returnTo=${encodeURIComponent(`/records${search.size ? `?${search}` : ''}`)}`}>{t('signIn')}</Link></div>;
  if (auth.loading) return <p role="status">{t('common:loading')}</p>;
  if (auth.error) return <><Failure error={auth.error} /><Button onClick={auth.refresh}>{t('common:retry')}</Button></>;
  const view = usdOnly ? null : search.get('view');
  if (view === 'orders' || view === 'chain') {
    return <BusinessHistory key={`${auth.session.generation}:${view}`} scope={view === 'orders' ? 'account' : 'chain'} />;
  }
  return <div className="account-records">
    {!usdOnly && <RecordNavigation view="entries" />}
    {(!kind || kind === AccountKind.usd) && <PendingPayment key={`pending-${auth.session.generation}`} onConfirmed={businessIdx => {
      setSearch({ kind: AccountKind.usd, businessIdx }, { replace: true });
      setRevision(value => value + 1);
    }}/>}
    <div className="records-controls">
      {!usdOnly && <label>{t('recordAccount')}<select value={kind} onChange={event => change({ kind: event.target.value })}>
        <option value="">{t('allAccounts')}</option>
        {Object.entries(kindNames).map(([value, name]) => <option key={value} value={value}>{t(name)}</option>)}
      </select></label>}
      <Button size="small" onClick={() => setRevision(value => value + 1)}>{t('refreshRecords')}</Button>
    </div>
    <RecordFilters key={auth.session.generation} filters={filters} change={change} clear={clear}/>
    <p className="records-note">{t('recordsScope')} <Link to="/holds" state={{ from: usdOnly ? `/balance?${search}` : `/records?${search}` }}>{t('viewHolds')}</Link></p>
    <Statement key={JSON.stringify([auth.session.generation, kind, filters.activity, filters.businessIdx, revision])}
      query={{ kind, activity: filters.activity, businessIdx: filters.businessIdx }} clear={clear}/>
  </div>;
}

export function RecentRecords({ masked }: { masked: boolean }) {
  const { session, loading, error } = useAuth();
  const { t } = useTranslation();
  return <section className="recent-records">
    <div className="records-controls"><h2>{t('recordsRecent')}</h2><Link to="/records">{t('recordsViewAll')}</Link></div>
    {session.credential && !loading && !error &&
      <Statement key={session.generation} query={{}} recent masked={masked}/>}
  </section>;
}

function Statement({ query, recent = false, masked = false, clear }: { query: StatementQuery; recent?: boolean; masked?: boolean; clear?: () => void }) {
  const { t } = useTranslation();
  const [search] = useSearchParams();
  const { restored: previous, remember } = useRecordReturn();
  const restored = previous && 'entries' in previous ? previous : undefined;
  const { kind = '', businessIdx = '', activity = '' } = query;
  const [page, setPage] = useState<AccountEntriesData>(restored ?? { entries: [], nextCursor: '' });
  const [request, load] = useState(restored ? undefined : { before: '' });
  const [error, setError] = useState<unknown>();
  useEffect(() => {
    if (!request) return;
    const controller = new AbortController();
    void getEntries({ kind, businessIdx, activity }, request.before, controller.signal, recent ? recentLimit : ENTRY_PAGE_SIZE)
      .then(result => {
        if (controller.signal.aborted) return;
        setPage(previous => request.before ? { entries: [...previous.entries, ...result.entries], nextCursor: result.nextCursor } : result);
        load(undefined);
      }, cause => {
        if (!controller.signal.aborted) setError(cause);
      });
    return () => controller.abort();
  }, [kind, businessIdx, activity, request, recent]);
  const filters = readFilters(search);
  const local = !recent && !!(filters.start || filters.end || filters.direction);
  const rows = local ? page.entries.filter(entry => matchesLocal(entry, filters)) : page.entries;
  const filtered = local || !!activity || !!businessIdx;
  return <>
    {local && <p className="record-count" role="status">{t('recordsLoaded', { matched: rows.length, loaded: page.entries.length })}</p>}
    {!request && !rows.length && <div className="records-empty">
      <p>{t(filtered ? (page.nextCursor ? 'recordsNoLoaded' : 'recordsNoMatch') : 'noAccountEntries')}</p>
      {filtered ? !activity && !businessIdx && !filters.start && !filters.end &&
        <Button size="small" onClick={clear}>{t('recordsClear')}</Button> :
        !recent && <Link to={kind && kind !== AccountKind.usd ? '/rewards' : '/wallet'}>{t(kind && kind !== AccountKind.usd ? 'rewards' : 'wallet')}</Link>}
    </div>}
    <StatementRows entries={rows} recent={recent} masked={masked} onFollow={detail => remember(detail, page)}/>
    {error ? <><Failure error={error}/><Button onClick={() => { setError(undefined); load({ before: page.nextCursor }); }}>{t('common:retry')}</Button></> :
      request ? <p role="status">{t('common:loading')}</p> :
        !recent && page.nextCursor && <Button onClick={() => load({ before: page.nextCursor })}>{t('loadMoreRecords')}</Button>}
  </>;
}
