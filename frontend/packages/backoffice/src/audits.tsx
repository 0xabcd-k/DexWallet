import { useEffect, useState } from 'react';
import { useLocation, useSearchParams } from 'react-router';
import { useTranslation } from '@dexwallet/i18n';
import { Button, Table } from 'antd';
import { decodeData } from '@dexwallet/api-client';
import type { BackofficeAuditData, BackofficeAuditItem } from '@dexwallet/api-contract/platform';
import { useAuth, Failure } from './auth';
import { auditFields, AuditFilters, AuditLink, auditPath } from './audit-filters';
import { utcTime } from './order-list';
import { Paging } from './paging';

export function Audits() {
  const { session } = useAuth();
  const location = useLocation();
  return <AuditHistory key={session.generation + location.key}/>;
}

function AuditHistory() {
  const { client } = useAuth();
  const { t } = useTranslation();
  const [params] = useSearchParams();
  const fields = auditFields(params);
  const [{ page, throughId }, setPage] = useState({ page: 1, throughId: 0 });
  const [revision, setRevision] = useState(0);
  const [data, setData] = useState<BackofficeAuditData>();
  const [error, setError] = useState<unknown>();
  const path = auditPath(fields, page, throughId, 'page');
  useEffect(() => {
    const c = new AbortController();
    setData(undefined);
    setError(undefined);
    void client.request(path, decodeData<BackofficeAuditData>, { signal: c.signal }).then(
      v => { if (!c.signal.aborted) setData(v); },
      e => { if (!c.signal.aborted) setError(e); },
    );
    return () => c.abort();
  }, [client, path, revision]);
  const busy = !data && error === undefined;
  const ceiling = throughId || data?.items[0]?.id || 0;
  const displayValue = (row: BackofficeAuditItem, value: string) => {
    if (row.action === 'transaction_restriction' && value) {
      const [scope, status, revision] = value.split(' ');
      return [t('scope_' + scope), t(status === 'restricted' ? 'scopeBlocked' : 'scopeAllowed'), revision].join(' · ');
    }
    if (row.action === 'change_status' || row.action === 'create_account') {
      if (value === 'active') return t('boActive');
      if (value === 'disabled') return t('boDisabled');
    }
    return value || '—';
  };
  return (
    <section className="desktop-page">
      <h1>{t('boAudits')}</h1>
      <AuditFilters fields={fields} throughId={data ? ceiling : 0}/>
      {error !== undefined && <>
        <Failure error={error}/>
        <Button onClick={() => setRevision(n => n + 1)}>{t('common:retry')}</Button>
      </>}
      <Table<BackofficeAuditItem>
        rowKey="id"
        dataSource={data?.items ?? []}
        loading={busy}
        pagination={false}
        locale={{ emptyText: data ? t('auEmpty') : '—' }}
        scroll={{ x: 1000 }}
        columns={[
          { title: t('auTime'), render: (_, r) => utcTime(r.createdAt * 1000) },
          { title: t('boActor'), render: (_, r) => <>{t('boRealm_' + r.actorRealm, r.actorRealm)} {r.actorIdx}</> },
          { title: t('boAction'), render: (_, r) => t('boAction_' + r.action, r.action) },
          { title: t('boTarget'), render: (_, r) => <>{t('boRealm_' + r.targetRealm, r.targetRealm)} {r.targetEmail || r.targetIdx}</> },
          { title: t('boResult'), render: (_, r) => t('boResult_' + r.result, r.result) },
        ]}
        expandable={{
          expandedRowRender: r => (
            <div>
              <p>{t('auID')}: {r.id} · {t('auCode')}: {r.action}</p>
              <p>{t('boBefore')}: {displayValue(r, r.beforeValue)}</p>
              <p>{t('boAfter')}: {displayValue(r, r.afterValue)}</p>
              <p>{t('boReason')}: {r.reason || '—'}</p>
              <p>{t('auTargetIdx')}: {r.targetIdx || '—'} {r.targetIdx &&
                <AuditLink fields={{ targetRealm: r.targetRealm, targetIdx: r.targetIdx }}/>}</p>
              <p>{t('boTrace')}: {r.traceId || '—'} {r.traceId &&
                <AuditLink fields={{ traceId: r.traceId }} label="auTrace"/>}</p>
            </div>
          ),
        }}
      />
      <Paging page={page} count={data?.items.length ?? 0} hasMore={data?.hasMore ?? false} busy={busy}
        onPage={next => setPage({ page: next, throughId: ceiling })}/>
    </section>
  );
}
