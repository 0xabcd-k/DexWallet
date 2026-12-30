import { useEffect, useState } from 'react';
import { Link, useLocation } from 'react-router';
import { Button } from 'antd-mobile';
import { formatAmount, formatTime, useTranslation } from '@dexwallet/i18n';
import type { AccountHold } from '@dexwallet/api-contract/platform';
import { getHolds } from '../../api/holds';
import { Failure } from '../../auth/context';
import { BusinessReference } from '../records/business-reference';
import { holdTitles } from './index';

const previewLimit = 2;

export function ActiveReservations() {
  const { t } = useTranslation();
  const location = useLocation();
  const [rows, setRows] = useState<AccountHold[]>();
  const [error, setError] = useState<unknown>();
  const [revision, refresh] = useState(0);
  useEffect(() => {
    const controller = new AbortController();
    void getHolds('held', '', controller.signal).then(page => {
      if (!controller.signal.aborted) setRows(page.holds);
    }, cause => {
      if (!controller.signal.aborted) setError(cause);
    });
    return () => controller.abort();
  }, [revision]);
  if (error) return <div className="usd-hold-error">
    <strong>{t('usdHoldError')}</strong><Failure error={error}/>
    <Button onClick={() => { setError(undefined); refresh(n => n + 1); }}>{t('common:retry')}</Button>
  </div>;
  if (!rows?.length) return null;
  return <section className="usd-holds">
    <div className="usd-heading">
      <h2>{t('usdHoldSection')}</h2>
      <Link to="/holds?status=held" state={{ from: location.pathname + location.search }}>{t('viewHolds')}</Link>
    </div>
    {rows.slice(0, previewLimit).map(hold => <Reservation key={hold.idx} hold={hold}/>)}
  </section>;
}

function Reservation({ hold }: { hold: AccountHold }) {
  const { t, i18n } = useTranslation();
  const [expanded, setExpanded] = useState(false);
  const amount = formatAmount(hold.amount, hold.unit);
  return <div className="usd-hold">
    <button type="button" aria-expanded={expanded} onClick={() => setExpanded(!expanded)}>
      <span>{t(holdTitles[hold.businessType] ?? 'entryPayment')}<small>{t('holdHeld')}</small></span>
      <strong>{amount}</strong>
      <svg viewBox="0 0 24 24" aria-hidden="true"><path d="m6 9 6 6 6-6"/></svg>
    </button>
    {expanded && <div>
      <dl>
        <dt>{t('usdHoldReference')}</dt><dd><BusinessReference type={hold.businessType} idx={hold.businessIdx}/></dd>
        <dt>{t('common:time')}</dt><dd><time dateTime={hold.createdAt}>{formatTime(Date.parse(hold.createdAt), i18n.resolvedLanguage === 'zh-CN' ? 'zh-CN' : 'en')}</time></dd>
      </dl>
      <p>{t('usdHoldInfo')}</p>
    </div>}
  </div>;
}
