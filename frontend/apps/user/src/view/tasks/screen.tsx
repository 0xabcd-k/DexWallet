import type { ReactNode } from 'react';
import { Link } from 'react-router';
import { useTranslation } from '@dexwallet/i18n';
import './poster.less';

export function TaskScreen({ from, children, backState }: { from: string | undefined; children: ReactNode; backState?: unknown }) {
  const { t } = useTranslation();
  return <main className="task-detail">
    {from && <Link to={from} state={backState} replace className="task-back" aria-label={t('back')}>
      <svg viewBox="0 0 24 24" aria-hidden="true"><path d="m15 5-7 7 7 7" /></svg>
    </Link>}
    {children}
  </main>;
}
