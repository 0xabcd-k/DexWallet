import { useEffect, useState } from 'react';
import { useParams } from 'react-router';
import { Button } from 'antd-mobile';
import { useTranslation } from '@dexwallet/i18n';
import type { WithdrawalData } from '@dexwallet/api-contract/platform';
import { Failure, useAuth } from '../../auth/context';
import { getWithdrawal, sameWithdrawal } from '../../api/withdrawals';
import { Progress, ResultSummary, TransactionInfo } from '../payment/result';
import { explorerLink } from '../payment/explorer';
import { WithdrawalReceipt, withdrawalSymbols } from './history';

export default function WithdrawalDetail() {
  const { idx = '' } = useParams();
  const { session } = useAuth();
  return <ReceiptLookup key={`${session.generation}:${idx}`} idx={idx} />;
}

function ReceiptLookup({ idx }: { idx: string }) {
  const { t } = useTranslation();
  const [state, setState] = useState<{ row?: WithdrawalData; error?: unknown }>({});
  const [busy, setBusy] = useState(true);
  const [revision, setRevision] = useState(0);

  useEffect(() => {
    const controller = new AbortController();
    void getWithdrawal(idx, controller.signal).then(row => {
      if (state.row && !sameWithdrawal(state.row, row)) throw new TypeError('Withdrawal terms changed');
      return row;
    }).then(
      row => { if (!controller.signal.aborted) setState({ row }); },
      error => { if (!controller.signal.aborted) setState(prev => ({ ...prev, error })); },
    ).finally(() => { if (!controller.signal.aborted) setBusy(false); });
    return () => controller.abort();
  }, [idx, revision]);

  function refresh() {
    setBusy(true);
    setState(prev => ({ ...prev, error: undefined }));
    setRevision(value => value + 1);
  }

  return <section className="result-page" aria-label={t('wdDetail')}>
    {state.row ? <WithdrawalResult row={state.row}/> : <p>{t('wdOrder')} · {idx}</p>}
    {state.error !== undefined && <><p>{t('resultQueryFailed')}</p><Failure error={state.error}/></>}
    <Button disabled={busy} onClick={refresh}>{t(busy ? 'resultChecking' : state.row ? 'wdRefresh' : 'common:retry')}</Button>
  </section>;
}

function WithdrawalResult({ row }: { row: WithdrawalData }) {
  const { t } = useTranslation();
  const { symbol, ton, jetton } = withdrawalSymbols(row);
  const [network = ''] = row.assetId.split(':');
  const hash = ton || jetton ? row.tonReceiptHash : row.txSignature;
  const tone = row.status === 'completed' ? 'done' :
    ['failed', 'failure_review', 'rejected', 'cancelled', 'expired'].includes(row.status) ? 'failed' : 'waiting';
  const title = t('wd_' + row.status, { symbol });
  return <>
    <ResultSummary tone={tone} title={title} amount={row.totalUsd + ' USD'}>
      <small>{t('resultRequested')}</small>
    </ResultSummary>
    <div className="chain-receipt"><WithdrawalReceipt row={row} showTotal={false}/></div>
    <Progress steps={[{ title, tone }]}/>
    <TransactionInfo reference={row.idx} fields={[
      { label: t('resultNetwork'), value: t('chainNetwork_' + network) },
      { label: t('resultHash'), value: hash, copy: true, href: explorerLink(network, hash) },
      { label: t('wdTonBodyHash'), value: ton || jetton ? row.txSignature : undefined, copy: true },
    ]}/>
  </>;
}
