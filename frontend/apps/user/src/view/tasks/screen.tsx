import type { ReactNode } from 'react';
import { Link } from 'react-router';
import { useTranslation } from '@dexwallet/i18n';
import './poster.less';

export function TaskScreen({ from, children }: { from: string | undefined; children: ReactNode }) {
  const { t } = useTranslation();
  return <main className="task-detail">
    {from && <Link to={from} replace className="task-back" aria-label={t('back')}>
      <svg viewBox="0 0 24 24" aria-hidden="true"><path d="m15 5-7 7 7 7" /></svg>
    </Link>}
    {children}
    <nav className="task-home"><Link to="/wallet" aria-label={t('common:home')}>
      <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M3 10 12 3l9 7v9a2 2 0 0 1-2 2h-4v-7H9v7H5a2 2 0 0 1-2-2Z" /></svg>
    </Link></nav>
  </main>;
}
