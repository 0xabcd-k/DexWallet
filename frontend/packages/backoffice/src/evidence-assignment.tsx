import { useState } from 'react';
import { Button } from 'antd';
import { decodeData } from '@dexwallet/api-client';
import type { AssignExceptionRequest, AssignPaymentReviewData, AssignPaymentReviewRequest } from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { Failure, useAuth } from './auth';

interface Props {
  path: string;
  target: Pick<AssignExceptionRequest, 'kind'> | Pick<AssignPaymentReviewRequest, 'eventIdx' | 'quoteIdx'>;
  signature: string;
  revision: number;
  asOf: number;
  ownerName: string | undefined;
  evidence: string | undefined;
  refresh: () => void;
}

export function EvidenceAssignment({ path, target, signature, revision, asOf, ownerName, evidence, refresh }: Props) {
  const { t } = useTranslation(), { client } = useAuth();
  const [owner, setOwner] = useState(ownerName ?? '');
  const [missing, setMissing] = useState(evidence ?? '');
  const [next, setNext] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  const nextCheckAt = Date.parse(next + 'Z');
  const valid = owner.trim() && missing.trim() && nextCheckAt > asOf && nextCheckAt <= Date.UTC(9999, 11, 31, 23, 59);
  async function submit() {
    if (busy || !valid || error || !signature) return;
    const body: AssignPaymentReviewRequest | AssignExceptionRequest = {
      ...target,
      signature, revision, owner: owner.trim(),
      missingEvidence: missing.trim(), nextCheckAt,
    };
    setBusy(true);
    try {
      await client.request(path + '/assign', decodeData<AssignPaymentReviewData>, { method: 'POST', body });
      refresh();
    } catch (e) { setError(e); setBusy(false); }
  }
  return <>
    <p>{t('prHandoffHelp')}</p>
    <form onSubmit={e => { e.preventDefault(); void submit(); }}>
      <label>{t('prOwner')}<input value={owner} required maxLength={96} onChange={e => setOwner(e.target.value)}/></label>
      <label>{t('prNext')}<input type="datetime-local" required value={next} onChange={e => setNext(e.target.value)}/></label>
      <label className="pr-wide">{t('prMissing')}<textarea value={missing} required maxLength={512} rows={2}
        onChange={e => setMissing(e.target.value)}/></label>
      <Button type="primary" htmlType="submit" loading={busy} disabled={!valid || !!error}>{t('prSave')}</Button>
      {next && !(nextCheckAt > asOf) && <p role="alert">{t('prFuture')}</p>}
    </form>
    {error !== undefined && <><Failure error={error}/><p>{t('prRefresh')}</p></>}
  </>;
}
