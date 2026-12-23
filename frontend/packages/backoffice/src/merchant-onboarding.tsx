import { QueueBack, useQueueFocus } from './queue-focus';
import { useEffect, useState } from 'react';
import { Link } from 'react-router';
import { Button, Input, Space, Table } from 'antd';
import { decodeData, decodeItems } from '@dexwallet/api-client';
import type { MerchantDetails, MerchantOnboardingData, ReviewMerchantApplicationRequest, SaveMerchantApplicationRequest } from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { Failure, useAuth } from './auth';
import { Paging } from './paging';

type Application = MerchantOnboardingData;
type Decision = ReviewMerchantApplicationRequest['decision'];
const fields = [
  ['legalName', 160], ['region', 64], ['registrationNumber', 96], ['contactName', 96],
  ['contactEmail', 254], ['displayName', 120], ['purpose', 512],
] as const satisfies ReadonlyArray<readonly [keyof MerchantDetails, number]>;
const decisions: Partial<Record<Application['state'], readonly Decision[]>> = {
  pending: ['approve', 'return'], active: ['pause'], paused: ['resume'],
};

function Summary({ row }: { row: Application }) {
  const { t } = useTranslation();
  return <dl className="merchant-summary">
    <dt>{t('moStatus')}</dt><dd>{t('mo_' + row.state)}</dd>
    <dt>{t('moEnterprise')}</dt><dd>{row.enterpriseIdx}</dd>
    {row.merchantIdx && <><dt>{t('moMerchantId')}</dt><dd>{row.merchantIdx}</dd>
      <dt>{t('opRevision')}</dt><dd>{row.revision}</dd></>}
    {row.reason && <><dt>{t('boReason')}</dt><dd>{row.reason}</dd></>}
  </dl>;
}

function Profile({ row }: { row: Application }) {
  const { t } = useTranslation();
  return <dl className="merchant-summary">{fields.map(([key]) =>
    <div key={key}><dt>{t('mo_' + key)}</dt><dd>{row.details[key]}</dd></div>)}</dl>;
}

function ApplicationForm({ row, onSaved }: { row: Application; onSaved: () => void }) {
  const { client } = useAuth(), { t } = useTranslation();
  const [details, setDetails] = useState<MerchantDetails>({
    ...row.details, contactEmail: row.state === 'ready' ? row.accountEmail : row.details.contactEmail ?? '',
  });
  const [busy, setBusy] = useState(false), [error, setError] = useState<unknown>();
  async function save(operation: SaveMerchantApplicationRequest['operation']) {
    setBusy(true);
    setError(undefined);
    try {
      await client.request('/onboarding', decodeData<Application>, { method: 'POST',
        body: { enterpriseIdx: row.enterpriseIdx, revision: row.revision, operation, details } satisfies SaveMerchantApplicationRequest });
      onSaved();
    } catch (cause) { setError(cause); } finally { setBusy(false); }
  }
  return <form className="bo-form" onSubmit={event => { event.preventDefault(); void save('submit'); }}>
    {fields.map(([key, limit]) => <label key={key}>{t('mo_' + key)}
      <Input value={details[key] ?? ''} maxLength={limit} required disabled={busy} type={key === 'contactEmail' ? 'email' : 'text'}
        onChange={e => setDetails({ ...details, [key]: e.target.value })}/>
    </label>)}
    <Space><Button disabled={busy} onClick={() => void save('save')}>{t('moSave')}</Button>
      <Button type="primary" htmlType="submit" disabled={busy}>{t('moSubmit')}</Button></Space>
    {error !== undefined && <Failure error={error}/>}
  </form>;
}

export function MerchantOnboarding() {
  const { client, session } = useAuth(), { t } = useTranslation();
  const [row, setRow] = useState<Application>(), [error, setError] = useState<unknown>(), [refresh, setRefresh] = useState(0);
  useEffect(() => {
    const c = new AbortController();
    setError(undefined); setRow(undefined);
    void client.request('/onboarding', decodeData<Application>, { signal: c.signal }).then(
      v => { if (!c.signal.aborted) setRow(v); }, e => { if (!c.signal.aborted) setError(e); });
    return () => c.abort();
  }, [client, session.generation, refresh]);
  return <section className="desktop-page"><h1>{t('moTitle')}</h1>
    <Button onClick={() => setRefresh(n => n + 1)}>{t('opRefresh')}</Button>
    {error !== undefined ? <Failure error={error}/> : !row ? <p role="status">{t('common:loading')}</p> :
      row.state === 'unbound' ? <p>{t('mo_unbound')}</p> : <><Summary row={row}/>
        {['ready', 'draft', 'returned'].includes(row.state)
          ? <ApplicationForm key={row.enterpriseIdx + '/' + row.revision} row={row} onSaved={() => setRefresh(n => n + 1)}/>
          : <Profile row={row}/>}</>}
  </section>;
}

export function MerchantReview({ row, onSaved, onBusy }: { row: Application; onSaved: () => void; onBusy?: (busy: boolean) => void }) {
  const [confirming, setConfirming] = useState<Decision>();
  const { client } = useAuth(), { t } = useTranslation();
  const [reason, setReason] = useState(''), [busy, setBusy] = useState(false), [error, setError] = useState<unknown>();
  async function review(decision: Decision) {
    setBusy(true); onBusy?.(true); setError(undefined);
    try {
      await client.request('/merchant-applications/' + encodeURIComponent(row.merchantIdx) + '/review', decodeData<Application>, {
        method: 'POST', body: { decision, reason, revision: row.revision } satisfies ReviewMerchantApplicationRequest,
      });
      onSaved();
    } catch (e) { setError(e); } finally { setBusy(false); onBusy?.(false); setConfirming(undefined); }
  }
  const actions = decisions[row.state] ?? [];
  return <div className="bo-form"><Summary row={row}/><Profile row={row}/>
    {actions.length > 0 && <><label>{t('moReviewReason')}
      <Input.TextArea maxLength={512} value={reason} disabled={busy || !!confirming} onChange={e => setReason(e.target.value)}/></label>
      {row.state === 'paused' && !confirming && <p>{t('mmPaused')}</p>}
      {confirming ? <>
        <strong>{t(confirming === 'pause' ? 'mmConfirmPause' : 'mmConfirmResume', { idx: row.merchantIdx, name: row.details.displayName })}</strong>
        <p>{t(confirming === 'pause' ? 'mmPaused' : 'mmResume')}</p>
        <Space><Button danger={confirming === 'pause'} loading={busy} onClick={() => void review(confirming)}>{t('boConfirm')}</Button>
          <Button disabled={busy} onClick={() => setConfirming(undefined)}>{t('boCancel')}</Button></Space>
      </> : <Space wrap>{actions.map(action => <Button key={action} disabled={busy || !reason.trim() || error !== undefined}
        onClick={() => action === 'pause' || action === 'resume' ? setConfirming(action) : void review(action)}>
        {t('mo_' + action)}</Button>)}</Space>}</>}
    {error !== undefined && <><Failure error={error}/><Button onClick={onSaved}>{t('mmReload')}</Button></>}
  </div>;
}

export function MerchantApplications() {
  const { client, session } = useAuth(), { t } = useTranslation();
  const [page, setPage] = useState(1), [refresh, setRefresh] = useState(0);
  const { idx, query } = useQueueFocus(page);
  const [rows, setRows] = useState<Application[]>(), [error, setError] = useState<unknown>();
  useEffect(() => {
    const c = new AbortController();
    setRows(undefined); setError(undefined);
    void client.request('/merchant-applications' + query, decodeItems<Application>(), { signal: c.signal }).then(
      v => { if (!c.signal.aborted) setRows(v); }, e => { if (!c.signal.aborted) setError(e); });
    return () => c.abort();
  }, [client, session.generation, query, refresh]);
  const reload = () => setRefresh(n => n + 1);
  return <section className="desktop-page"><h1>{t('moQueue')}</h1>{idx && <QueueBack/>}<Button onClick={reload}>{t('opRefresh')}</Button>
    {error !== undefined ? <Failure error={error}/> : !rows ? <p role="status">{t('common:loading')}</p> :
      <Table rowKey="merchantIdx" dataSource={rows} pagination={false} columns={[
        { title: t('mo_displayName'), render: (_, row) => <Link to="/merchants" state={{ merchantIdx: row.merchantIdx }}>{row.details.displayName}</Link> },
        { title: t('mo_legalName'), dataIndex: ['details', 'legalName'] },
        { title: t('boEmail'), dataIndex: 'accountEmail' },
        { title: t('moStatus'), render: (_, r) => t('mo_' + r.state) },
      ]} expandable={{ defaultExpandAllRows: !!idx, expandedRowRender: row => <MerchantReview key={row.merchantIdx + '/' + row.revision} row={row} onSaved={reload}/> }}/>}
    {!idx && <Paging page={page} count={rows?.length ?? 0} busy={!rows && !error} onPage={setPage}/>}
  </section>;
}
