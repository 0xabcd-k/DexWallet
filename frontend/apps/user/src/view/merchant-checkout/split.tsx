import { createContext, useContext, useMemo, useState, type ReactNode } from 'react';
import { useTranslation } from '@dexwallet/i18n';
import { cents } from '../../api/transfers';
import { formatCents } from '../../api/reward-transfers';

type Contribution = { balance: string; remainder: string };
const Split = createContext<Contribution | null | undefined>(undefined);
export const useContribution = () => useContext(Split);

// One USD principal for the order, independent of the selected network or wallet.
export function CheckoutSplit({ total, available, useChain, useBalance, children }: {
  total: string; available: string; useChain?: (() => void) | undefined; useBalance?: (() => void) | undefined; children: ReactNode;
}) {
  const { t } = useTranslation();
  const due = cents(total)!, funds = cents(available)!;
  const [value, setValue] = useState(() => formatCents(funds < due ? funds : due));
  const [editing, setEditing] = useState(false);
  const amount = cents(value);
  const issue = amount === undefined ? 'invalidTransferAmount' : amount > funds ? 'transferInsufficient'
    : amount > due ? 'checkoutTooMuch' : amount === 0n ? 'checkoutNeedsBalance' : '';
  const covered = !issue && amount === due;
  const remainder = amount !== undefined && amount <= due ? formatCents(due - amount) : undefined;
  // Each edit invalidates all previous offers, including an old response for a later identical amount.
  const split = useMemo(() => !issue && !covered && remainder ? { balance: value, remainder } : null,
    [value, issue, covered, remainder]);
  return <Split.Provider value={split}>
    <section className="checkout-split">
      <div><span>{t('availableBalance')}</span><bdi>${available}</bdi></div>
      {editing ? <label>{t('combinedBalanceShare')}
        <input inputMode="decimal" maxLength={21} value={value} autoComplete="off" autoFocus
          aria-invalid={!!issue} onChange={event => setValue(event.target.value)}/>
      </label> : <div><span>{t('checkoutBalancePart')}</span><bdi>${value}</bdi></div>}
      <div><span>{t('checkoutRemainder')}</span><strong>{remainder === undefined ? '—' : '$' + remainder}</strong></div>
      {issue && <p role="alert">{t(issue)}</p>}
      {covered && <p>{t('checkoutCovered')}</p>}
      <div className="split-actions">
        <button type="button" aria-expanded={editing} disabled={editing && !!issue}
          onClick={() => setEditing(!editing)}>{t(editing ? 'checkoutUse' : 'checkoutAdjust')}</button>
        {useChain && <button type="button" onClick={useChain}>{t('checkoutDisable')}</button>}
      </div>
      {covered && useBalance && <button type="button" onClick={useBalance}>{t('checkoutUseBalance')}</button>}
    </section>
    {children}
  </Split.Provider>;
}
