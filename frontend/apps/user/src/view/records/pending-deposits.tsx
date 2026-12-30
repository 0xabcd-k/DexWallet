import { useEffect, useState } from 'react';
import { Button } from 'antd-mobile';
import { formatAmount, formatTime, useTranslation } from '@dexwallet/i18n';
import type { PendingDepositsData } from '@dexwallet/api-contract/platform';
import { pendingDeposits } from '../../api/pending-deposits';
import { Failure } from '../../auth/context';
import { DepositAsset } from './deposit-credit-receipt';

export function PendingDeposits({ onRefresh }: { onRefresh: () => void }) {
  const { t, i18n } = useTranslation();
  const [before, setBefore] = useState('');
  const [revision, setRevision] = useState(0);
  const [page, setPage] = useState<PendingDepositsData>();
  const [error, setError] = useState<unknown>();

  useEffect(() => {
    const controller = new AbortController();
    setPage(undefined);
    setError(undefined);
    void pendingDeposits(before, controller.signal).then(result => {
      if (!controller.signal.aborted) setPage(result);
    }, cause => {
      if (!controller.signal.aborted) setError(cause);
    });
    return () => controller.abort();
  }, [before, revision]);

  function refresh() {
    setBefore('');
    setRevision(n => n + 1);
    onRefresh();
  }

  if (page && !page.items.length && !before) return null;
  return <section aria-labelledby="pending-deposits-title">
    <div className="records-controls">
      <h2 id="pending-deposits-title">{t('pendingDeposits')}</h2>
      <Button size="small" onClick={refresh}>{t('wdRefresh')}</Button>
    </div>
    {error ? <><Failure error={error}/><Button onClick={() => setRevision(n => n + 1)}>{t('common:retry')}</Button></> :
      !page ? <p role="status">{t('common:loading')}</p> :
      page.items.length === 0 ? <p className="records-empty">{t('pendingDepositsEmpty')}</p> :
      <ol className="records-list">{page.items.map(row => <li key={row.quoteIdx}>
        <strong>{t('pendingDeposit_' + row.state)}</strong>
        <dl>
          <dt>{t('depositCreditAsset')}</dt><dd><DepositAsset assetId={row.assetId}/></dd>
          <dt>{t('pendingDepositTarget')}</dt><dd>{formatAmount(row.targetUsd, 'USD')}</dd>
          <dt>{t('pendingDepositOrder')}</dt><dd>{row.orderIdx}</dd>
          <dt>{t('pendingDepositConfirmed')}</dt><dd><time dateTime={new Date(row.confirmedAt).toISOString()}>
            {formatTime(row.confirmedAt, i18n.resolvedLanguage === 'zh-CN' ? 'zh-CN' : 'en')}</time></dd>
        </dl>
      </li>)}</ol>}
    {page?.nextCursor && <Button onClick={() => setBefore(page.nextCursor!)}>{t('pendingDepositNext')}</Button>}
    {before && <Button onClick={() => setBefore('')}>{t('wdFirst')}</Button>}
  </section>;
}
