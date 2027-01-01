import type { ReactNode } from 'react';
import { useTranslation } from '@dexwallet/i18n';
import { TaskStage } from '../tasks/stage';
import './style.less';

export function TransferScreen({ title, back, children }: {
  title: string; back: string | (() => void); children: ReactNode;
}) {
  return <main className="task-detail task-journey rt-page">
    <TaskStage title={title} back={back}>{children}</TaskStage>
  </main>;
}

export function TransferAmount({ amount, credited = false }: { amount: string; credited?: boolean }) {
  const value = (credited ? '+$' : '$') + amount;
  return <strong style={{ fontSize: `min(var(--rt-amount-size), ${145 / value.length}cqi)` }}>{value}</strong>;
}

export function TransferAccounts({ fee, showSource }: { fee: string; showSource?: boolean }) {
  const { t } = useTranslation();
  return <dl className="rt-fields">
    {showSource && <><dt>{t('rtSource')}</dt><dd>{t('rewardCash')}</dd></>}
    <dt>{t('rtDestination')}</dt><dd>{t('rtOwnUsd')}</dd>
    <dt>{t('rtFee')}</dt><dd>${fee}</dd>
  </dl>;
}
