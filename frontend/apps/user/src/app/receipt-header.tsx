import { Link, useLocation } from 'react-router';
import { useTranslation } from '@dexwallet/i18n';
import { safeReturn } from './navigation';

export function ReceiptHeader({ title, fallback }: { title: string; fallback: string }) {
  const { t } = useTranslation();
  const location = useLocation();
  return <header className="wallet-subheader">
    <Link to={safeReturn(location.state, fallback)} state={location.state?.returnState} data-wallet-back replace aria-label={t('back')}>
      <svg viewBox="0 0 24 24" aria-hidden="true"><path d="m15 5-7 7 7 7"/></svg>
    </Link><h1>{t(title)}</h1>
  </header>;
}
