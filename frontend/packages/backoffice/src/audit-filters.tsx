import { useState } from 'react';
import { Link, useSearchParams } from 'react-router';
import { Button, Space } from 'antd';
import { useTranslation } from '@dexwallet/i18n';
import type { BackofficeAuditItem, BackofficeAuditRequestParams } from '@dexwallet/api-contract/platform';
import { CsvExport, csvFile } from './csv-export';
import { backofficeResources } from './locales';
import { utcTime } from './order-list';

type Fields = Omit<BackofficeAuditRequestParams, 'mode' | 'page' | 'throughId'>;
const keys: (keyof Fields)[] = [
  'actorRealm', 'actorIdx', 'targetRealm', 'targetIdx', 'action', 'result', 'fromDate', 'toDate', 'traceId',
];

function query(fields: Fields) {
  const params = new URLSearchParams();
  for (const key of keys) {
    const value = fields[key]?.trim();
    if (value) params.set(key, value);
  }
  return params;
}

export function auditFields(params: URLSearchParams) {
  const fields: Fields = {};
  for (const key of keys) {
    const value = params.get(key);
    if (value) fields[key] = value;
  }
  return fields;
}

export function auditPath(fields: Fields, page: number, throughId: number, mode: 'page' | 'export') {
  const params = query(fields);
  params.set('page', String(page));
  if (throughId) params.set('throughId', String(throughId));
  if (mode === 'export') params.set('mode', mode);
  return '/audits?' + params.toString();
}

export function AuditLink({ fields, label = 'auHistory' }: { fields: Fields; label?: string }) {
  const { t } = useTranslation();
  return <Link to={'/audits?' + query(fields).toString()}>{t(label)}</Link>;
}

function auditFile(items: BackofficeAuditItem[], t: ReturnType<typeof useTranslation>['t']) {
  const headers = ['auID', 'auTime', 'auActor', 'auActorIdx', 'boAction', 'auCode', 'auTarget', 'auTargetIdx',
    'auTargetEmail', 'boBefore', 'boAfter', 'boReason', 'boResult', 'boTrace'];
  return csvFile([headers.map(key => t(key)), ...items.map(r => [
    String(r.id), utcTime(r.createdAt * 1000), t('boRealm_' + r.actorRealm, r.actorRealm), r.actorIdx,
    t('boAction_' + r.action, r.action), r.action, t('boRealm_' + r.targetRealm, r.targetRealm), r.targetIdx,
    r.targetEmail, r.beforeValue, r.afterValue, r.reason, t('boResult_' + r.result, r.result), r.traceId,
  ])]);
}

const actors = ['admin', 'merchant', 'merchant_profile', 'super'];
const targets = ['user', 'limit_plan', 'task', 'draw_version', 'admin', 'merchant', 'enterprise', 'merchant_profile',
  'merchant_order', 'merchant_refund', 'sol_refund', 'base_refund', 'ton_refund', 'sol_settlement', 'treasury_move',
  'receipt_event', 'withdrawal', 'reward_transfer', 'sol_deposit', 'delivery'];
// Fee decisions are sourced from payout attempts in the review desk, outside this log.
const actions = Object.keys(backofficeResources.en)
  .filter(k => k.startsWith('boAction_') && k !== 'boAction_fee_decision')
  .map(k => k.slice('boAction_'.length));

export function AuditFilters({ fields, throughId }: { fields: Fields; throughId: number }) {
  const { t, i18n } = useTranslation();
  const [, setParams] = useSearchParams();
  const [draft, setDraft] = useState(fields);
  const dirty = query(draft).toString() !== query(fields).toString();
  const field = (key: keyof Fields) => ({
    value: draft[key] ?? '',
    onChange: (e: React.ChangeEvent<HTMLInputElement | HTMLSelectElement>) => {
      const value = e.target.value;
      setDraft({ ...draft, [key]: value, ...(key === 'actorRealm' && value === 'super' && { actorIdx: '' }) });
    },
  });
  function options(key: keyof Fields, prefix: string, values: string[]) {
    // Keep a linked action visible even when this client predates its translation.
    const selected = draft[key];
    const available = selected && !values.includes(selected) ? [...values, selected] : values;
    return <>
      <option value="">{t('omAny')}</option>
      {available.map(v => <option key={v} value={v}>{t(prefix + v, v)}</option>)}
    </>;
  }
  return <form className="bo-order-search" onSubmit={e => { e.preventDefault(); setParams(query(draft)); }}>
    <div className="bo-order-filter bo-audit-filter">
      <label>{t('auActor')}<select required={!!draft.actorIdx} {...field('actorRealm')}>{options('actorRealm', 'boRealm_', actors)}</select></label>
      <label>{t('auActorIdx')}<input disabled={draft.actorRealm === 'super'} inputMode="numeric" {...field('actorIdx')}/></label>
      <label>{t('auTarget')}<select required={!!draft.targetIdx} {...field('targetRealm')}>{options('targetRealm', 'boRealm_', targets)}</select></label>
      <label>{t('auTargetIdx')}<input inputMode="numeric" {...field('targetIdx')}/></label>
      <label>{t('auFrom')}<input type="date" max={draft.toDate} {...field('fromDate')}/></label>
      <label>{t('auTo')}<input type="date" min={draft.fromDate} {...field('toDate')}/></label>
      <label>{t('boTrace')}<input maxLength={64} {...field('traceId')}/></label>
      <label>{t('boAction')}<select {...field('action')}>{options('action', 'boAction_', actions)}</select></label>
      <label>{t('boResult')}<select {...field('result')}>{options('result', 'boResult_', ['success', 'failure', 'unknown'])}</select></label>
    </div>
    <div className="bo-order-bar">
      <Space>
        <Button type="primary" htmlType="submit">{t('boSearch')}</Button>
        <Button onClick={() => setParams({})}>{t('omReset')}</Button>
      </Space>
      {dirty ? <span className="bo-order-sub">{t('auApply')}</span> : throughId > 0 &&
        <CsvExport key={throughId + ':' + i18n.resolvedLanguage}
          path={auditPath(fields, 1, throughId, 'export')} name="activity.csv" empty="auEmpty" file={auditFile}/>}
    </div>
  </form>;
}
