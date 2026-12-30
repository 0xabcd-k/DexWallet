import { Link, useLocation } from 'react-router';
import { formatAmount, formatTime, useTranslation } from '@dexwallet/i18n';
import type { CombinedReturnProgress } from '@dexwallet/api-contract/platform';
import { appDownloadPath } from '../transfers/app-download';
import './return-progress.less';

export function validReturns(rows: CombinedReturnProgress[] | undefined) {
  return rows === undefined || (Array.isArray(rows) && rows.every(r => r &&
    typeof r.releasedUsd === 'string' && /^(0|[1-9]\d*)\.\d{2}$/.test(r.releasedUsd) && r.releasedUsd !== '0.00' &&
    typeof r.releasedAt === 'string' && Number.isFinite(Date.parse(r.releasedAt)) &&
    Number.isSafeInteger(r.pendingCount) && r.pendingCount >= 0 &&
    Number.isSafeInteger(r.returnedCount) && r.returnedCount >= 0 && r.pendingCount + r.returnedCount > 0));
}

export function ReturnProgress({ rows, mini }: { rows: CombinedReturnProgress[]; mini: boolean }) {
  const location = useLocation();
  const { t, i18n } = useTranslation();
  const pending = rows.some(r => r.pendingCount > 0);
  const partial = pending && rows.some(r => r.returnedCount > 0);
  return <section className="return-progress" aria-label={t('returnProgressTitle')}>
    <h2>{t('returnProgressTitle')}</h2>
    <strong role="status" data-pending={pending}>
      {t(partial ? 'returnPartial' : pending ? 'returnTracking' : 'returnAllDone')}
    </strong>
    <p>{t('returnSeparate')}</p>
    {rows.map((r, index) => <article key={index}>
      <time dateTime={r.releasedAt}>{t('returnReleasedAt')} · {formatTime(Date.parse(r.releasedAt), i18n.resolvedLanguage === 'zh-CN' ? 'zh-CN' : 'en')}</time>
      <dl>
        <div><dt>{t('returnBalanceReleased')}</dt><dd>{formatAmount(r.releasedUsd, 'USD')}</dd></div>
        {r.pendingCount > 0 && <div><dt>{t('returnPendingCount')}</dt><dd>{r.pendingCount}</dd></div>}
        {r.returnedCount > 0 && <div><dt>{t('returnDoneCount')}</dt><dd>{r.returnedCount}</dd></div>}
      </dl>
    </article>)}
    <p>{t(pending ? 'returnCheckAgain' : 'returnCheckWallet')}</p>
    {mini && <Link to={appDownloadPath} state={{ from: location.pathname + location.search }}>{t('returnInApp')}</Link>}
  </section>;
}
