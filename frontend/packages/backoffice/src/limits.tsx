import { useEffect, useState } from 'react';
import { Alert, Button, Input, Space, Tag } from 'antd';
import { ApiError, decodeData } from '@dexwallet/api-client';
import { randomToken } from '@dexwallet/session';
import { useTranslation } from '@dexwallet/i18n';
import type {
  AssignLimitPlanRequest, CreateLimitPlanRequest, LimitPlanDraft, LimitPlanPreviewData, LimitPlansData,
  PreviewLimitPlanRequest, TransferLimitPlan, TransferPolicyData, UserLimitPlanPreviewData,
} from '@dexwallet/api-contract/platform';
import { AuditLink } from './audit-filters';
import { Failure, useAuth } from './auth';
import { Paging } from './paging';

const plansPath = '/transfer-limit-plans';
const amountKeys = ['minAmount', 'maxAmount', 'dailyOutgoingLimit'] as const;

function usePlans() {
  const { client } = useAuth();
  const [page, setPage] = useState(1);
  const [revision, setRevision] = useState(0);
  const [data, setData] = useState<LimitPlansData>();
  const [error, setError] = useState<unknown>();
  useEffect(() => {
    const c = new AbortController();
    setData(undefined);
    setError(undefined);
    void client.request(`${plansPath}?page=${page}`, decodeData<LimitPlansData>, { signal: c.signal }).then(
      v => { if (!c.signal.aborted) setData(v); },
      e => { if (!c.signal.aborted) setError(e); },
    );
    return () => c.abort();
  }, [client, page, revision]);
  return { data, error, page, setPage, reload: () => setRevision(n => n + 1) };
}

function PlanSummary({ plan }: { plan: TransferLimitPlan }) {
  const { t } = useTranslation();
  return <div className="lp-summary"><strong>{plan.name}</strong> · {plan.idx}
    <p>{t('boPlanAmounts', { min: plan.minAmount, max: plan.maxAmount, daily: plan.dailyOutgoingLimit })}</p>
  </div>;
}

function Comparison({ before, after, impact }: {
  before: TransferLimitPlan;
  after: LimitPlanDraft;
  impact?: UserLimitPlanPreviewData;
}) {
  const { t } = useTranslation();
  const rows = amountKeys.map(key => [t('boPlan_' + key), before[key], after[key]] as const);
  return <table className="lp-diff">
    <thead><tr><th>{t('lpParameter')}</th><th>{t('boBefore')}</th><th>{t('boAfter')}</th></tr></thead>
    <tbody>
      <tr><th scope="row">{t('boPlan_name')}</th><td>{before.name}</td><td>{after.name}</td></tr>
      {rows.map(([title, from, to]) => <tr key={title}><th scope="row">{title}</th>
        <td>{from}</td><td>{from === to ? to : <strong>{to}</strong>}</td></tr>)}
      {impact && <>
        <tr><th scope="row">{t('lpRemaining')}</th><td>{impact.current.remainingToday}</td><td>{impact.remainingAfter}</td></tr>
        <tr><th scope="row">{t('lpMaximum')}</th><td>{impact.maxBefore}</td><td><strong>{impact.maxAfter}</strong></td></tr>
      </>}
    </tbody>
  </table>;
}

export function Limits() {
  const { session } = useAuth();
  return <PlanCatalog key={session.generation}/>;
}

function PlanCatalog() {
  const { client } = useAuth();
  const { t } = useTranslation();
  const list = usePlans();
  const [base, setBase] = useState<TransferLimitPlan>();
  const [compareIdx, setCompareIdx] = useState('');
  const [draft, setDraft] = useState<LimitPlanDraft>();
  const [preview, setPreview] = useState<LimitPlanPreviewData>();
  const [pending, setPending] = useState<CreateLimitPlanRequest>();
  const [published, setPublished] = useState<TransferLimitPlan>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  const source = base ?? list.data?.defaultPlan;
  const form = draft ?? (source && {
    name: '', minAmount: source.minAmount, maxAmount: source.maxAmount, dailyOutgoingLimit: source.dailyOutgoingLimit,
  });
  const locked = busy || !!pending;
  function edit(value: LimitPlanDraft) {
    setDraft(value);
    setError(undefined);
    setPublished(undefined);
    setPreview(undefined);
  }
  async function review() {
    if (!source || !form || locked) return;
    setBusy(true);
    setPreview(undefined);
    setError(undefined);
    try {
      const body: PreviewLimitPlanRequest = { basePlanIdx: source.idx, candidate: form };
      const result = await client.request(plansPath + '/preview', decodeData<LimitPlanPreviewData>, { method: 'POST', body });
      setDraft(result.candidate);
      setPreview(result);
    } catch (e) { setError(e); }
    finally { setBusy(false); }
  }
  async function publish() {
    if (!preview || busy) return;
    const body = pending ?? { ...preview.candidate, requestKey: randomToken() };
    setBusy(true);
    setError(undefined);
    setPending(body);
    try {
      const created = await client.request(plansPath, decodeData<TransferLimitPlan>, { method: 'POST', body });
      setPublished(created);
      setPending(undefined);
      setPreview(undefined);
      setDraft(undefined);
      setCompareIdx('');
      list.setPage(1);
      list.reload();
    } catch (e) {
      setError(e);
      if (e instanceof ApiError && e.code && ['INVALID_ARGUMENT', 'CONFLICT', 'PERMISSION_DENIED'].includes(e.code)) {
        setPending(undefined);
        setPreview(undefined);
      }
    } finally { setBusy(false); }
  }
  return <section className="desktop-page limit-catalog">
    <h1>{t('boLimits')}</h1>
    <p>{t('boImmutablePlans')}</p>
    {list.error !== undefined && <><Failure error={list.error}/><Button onClick={list.reload}>{t('common:retry')}</Button></>}
    {published && <Alert type="success" role="status" title={t('lpPublished', { name: published.name, idx: published.idx })}/>}
    {source && form && <div className="lp-editor">
      <form onSubmit={e => { e.preventDefault(); void review(); }}>
        <h2>{t('lpNew')}</h2>
        <p>{t('lpBase', { name: source.name, idx: source.idx })}</p>
        <label>{t('boPlan_name')}<Input value={form.name} required maxLength={128} disabled={locked}
          onChange={e => edit({ ...form, name: e.target.value })}/></label>
        {amountKeys.map(key => <label key={key}>{t('boPlan_' + key)}
          <Input inputMode="decimal" value={form[key]} maxLength={21} required disabled={locked}
            onChange={e => edit({ ...form, [key]: e.target.value })}/></label>)}
        <Button htmlType="submit" type={preview ? 'default' : 'primary'} disabled={locked || !form.name.trim()}>{t('lpPreview')}</Button>
      </form>
      <div className="lp-review">
        <h2>{t('lpImpact')}</h2>
        {!preview && <><p>{t('lpRules')}</p><p>{t('lpNoChange')}</p></>}
        {preview && <>
          <Comparison before={preview.basePlan} after={preview.candidate}/>
          <p>{t('lpBaseUsers', { total: preview.baseUserCount })}</p>
          <p>{t('lpNoChange')}</p>
          {pending && !busy && <p>{t('boPlanUnknown')}</p>}
          <Button type="primary" disabled={busy} onClick={() => void publish()}>{t(pending ? 'boRetryPlan' : 'boCreatePlan')}</Button>
        </>}
        {error !== undefined && (error instanceof ApiError && error.code === 'INVALID_ARGUMENT'
          ? <Alert role="alert" type="error" title={t('lpInvalid')}/> : <Failure error={error}/>)}
      </div>
    </div>}
    <h2>{t('lpVersions')}</h2>
    <ul className="lp-list">{list.data?.plans.map(plan => <li key={plan.idx}>
      <div className="lp-row">
        <div>
          {plan.idx === list.data?.defaultPlan.idx && <Tag color="green">{t('lpDefault')}</Tag>}
          {plan.idx === source?.idx && <Tag>{t('lpSelected')}</Tag>}
          <PlanSummary plan={plan}/>
        </div>
        <Space wrap>
          {plan.idx !== source?.idx && <>
            <Button disabled={locked} onClick={() => {
              setBase(plan);
              setDraft({ name: form?.name ?? '', minAmount: plan.minAmount, maxAmount: plan.maxAmount, dailyOutgoingLimit: plan.dailyOutgoingLimit });
              setPreview(undefined); setPublished(undefined); setError(undefined); setCompareIdx('');
            }}>{t('lpUseBase')}</Button>
            <Button aria-expanded={compareIdx === plan.idx}
              onClick={() => setCompareIdx(compareIdx === plan.idx ? '' : plan.idx)}>{t('lpCompare')}</Button>
          </>}
          <AuditLink fields={{ targetRealm: 'limit_plan', targetIdx: plan.idx }}/>
        </Space>
      </div>
      {source && compareIdx === plan.idx && <Comparison before={source} after={plan}/>}
    </li>)}</ul>
    <Paging page={list.page} count={list.data?.plans.length ?? 0} hasMore={list.data?.hasMore ?? false}
      busy={locked || !list.data} onPage={p => { setCompareIdx(''); list.setPage(p); }}/>
  </section>;
}

export function UserLimitPlan({ idx }: { idx: string }) {
  const { client } = useAuth();
  const { t, i18n } = useTranslation();
  const list = usePlans();
  const path = '/users/' + idx + '/transfer-limit-plan';
  const [policy, setPolicy] = useState<TransferPolicyData>();
  const [selected, setSelected] = useState('');
  const [preview, setPreview] = useState<UserLimitPlanPreviewData>();
  const [reason, setReason] = useState('');
  const [revision, setRevision] = useState(0);
  const [error, setError] = useState<unknown>();
  const [saving, setSaving] = useState(false);
  const [applied, setApplied] = useState(false);
  useEffect(() => {
    const c = new AbortController();
    setPolicy(undefined);
    setPreview(undefined);
    setError(undefined);
    async function load() {
      if (selected) {
        const v = await client.request(path + '/preview?' + new URLSearchParams({ planIdx: selected }),
          decodeData<UserLimitPlanPreviewData>, { signal: c.signal });
        if (!c.signal.aborted) { setPolicy(v.current); setPreview(v); }
      } else {
        const v = await client.request(path, decodeData<TransferPolicyData>, { signal: c.signal });
        if (!c.signal.aborted) setPolicy(v);
      }
    }
    void load().catch(e => { if (!c.signal.aborted) setError(e); });
    return () => c.abort();
  }, [client, path, revision, selected]);
  function choose(value: string) {
    setSelected(value);
    setPreview(undefined);
    setReason('');
    setApplied(false);
  }
  async function assign() {
    if (!preview || saving || !reason.trim() || preview.proposed.idx !== selected) return;
    setSaving(true);
    const body: AssignLimitPlanRequest = {
      planIdx: selected, expectedPlanIdx: preview.current.plan.idx, reason: reason.trim(),
      expectedUsedToday: preview.current.usedToday, expectedResetAt: preview.current.resetAt,
    };
    try {
      const updated = await client.request(path, decodeData<TransferPolicyData>, { method: 'PUT', body });
      choose('');
      setPolicy(updated);
      setApplied(true);
    } catch (e) {
      setPolicy(undefined);
      setPreview(undefined);
      setError(e);
    } finally { setSaving(false); }
  }
  const changed = preview && preview.proposed.idx === selected && preview.proposed.idx !== preview.current.plan.idx;
  const failed = error ?? list.error;
  return <section className="bo-form lp-assign">
    <h2>{t('boUserLimit')}</h2>
    <AuditLink fields={{ targetRealm: 'user', targetIdx: idx, action: 'assign_limit_plan' }} label="auAssignments"/>
    {applied && <div role="status">{t('lpAssigned')}</div>}
    {policy && <>
      <PlanSummary plan={policy.plan}/>
      <p>{t('boPlanUsage', { used: policy.usedToday, remaining: policy.remainingToday,
        reset: new Date(policy.resetAt).toLocaleString(i18n.resolvedLanguage) })}</p>
    </>}
    <label>{t('boChoosePlan')}
      <select value={selected} disabled={saving || !list.data || failed !== undefined} onChange={e => choose(e.target.value)}>
        <option value="">{t('boChoosePlan')}</option>
        {list.data?.plans.map(p => <option key={p.idx} value={p.idx} disabled={policy?.plan.idx === p.idx}>
          {p.name} · {p.idx}
        </option>)}
      </select>
    </label>
    <Paging page={list.page} count={list.data?.plans.length ?? 0} hasMore={list.data?.hasMore ?? false}
      busy={saving || !list.data || failed !== undefined} onPage={p => { choose(''); list.setPage(p); }}/>
    {selected && !policy && failed === undefined && <div role="status">{t('lpLoading')}</div>}
    {preview && changed && <>
      <Comparison before={preview.current.plan} after={preview.proposed} impact={preview}/>
      <p>{t('lpScope', { idx })}</p>
      {preview.maxAfter === '0.00' && <Alert role="alert" type="warning"
        title={t(preview.remainingAfter === '0.00' ? 'lpExhausted' : 'lpBelowMinimum')}/>}
      {preview.current.restrictedUntil && <p>{t('lpRestrictedUntil', {
        until: new Date(preview.current.restrictedUntil).toLocaleString(i18n.resolvedLanguage),
      })}</p>}
      {preview.current.transferRestricted && <p>{t('lpTransferBlocked')}</p>}
      {preview.current.merchantPaymentRestricted && <p>{t('lpMerchantBlocked')}</p>}
    </>}
    {preview && !changed && <p>{t('lpAlreadyCurrent')}</p>}
    <label>{t('boReason')}<Input.TextArea value={reason} onChange={e => setReason(e.target.value)} maxLength={512} disabled={saving || !changed}/></label>
    <Button type="primary" disabled={saving || !changed || !reason.trim() || failed !== undefined}
      onClick={() => void assign()}>{t('boAssignPlan')}</Button>
    {failed !== undefined && (failed instanceof ApiError && failed.code === 'CONFLICT'
      ? <Alert type="warning" role="alert" title={t('lpConflict')}/> : <Failure error={failed}/>)}
    <Button disabled={saving} onClick={() => { choose(''); list.reload(); setRevision(n => n + 1); }}>{t('boRefreshPlan')}</Button>
  </section>;
}
