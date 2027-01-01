import { useContext, useLayoutEffect, useRef, useState, type ReactNode } from 'react';
import { createPortal } from 'react-dom';
import { Link, useLocation } from 'react-router';
import { useTranslation } from '@dexwallet/i18n';
import { PaymentDepth } from '../../app/payment-navigation';
import { useAuth } from '../../auth/context';
import './result.less';

export const paymentHistory = '/records?view=payments';

type Tone = 'done' | 'waiting' | 'failed';

export function ResultSummary({ tone, title, amount, children }: {
  tone: Tone; title: string; amount: ReactNode; children: ReactNode;
}) {
  return <header className="result-summary" data-tone={tone}>
    <svg viewBox="0 0 24 24" aria-hidden="true">
      <path d={tone === 'done' ? 'm5 12 5 5L20 7' : tone === 'failed' ? 'm6 6 12 12M6 18 18 6' :
        'M12 3a9 9 0 1 0 0 18 9 9 0 1 0 0-18Zm0 4v5l3 2'}/>
    </svg>
    <h2 aria-live="polite">{title}</h2>
    {amount != null && <strong>{amount}</strong>}
    {children}
  </header>;
}

export type Step = { title: string; time?: string | undefined; tone?: Tone };

export function Progress({ steps }: { steps: Step[] }) {
  const { t } = useTranslation();
  return <section className="result-progress">
    <h3>{t('resultProgress')}</h3>
    <ol>{steps.map(({ title, time, tone }, i) =>
      <li key={i} data-tone={tone ?? 'done'}>{title}{time && <time>{time}</time>}</li>)}</ol>
  </section>;
}

type InfoField = { label: string; value: string | undefined; copy?: boolean; href?: string | undefined };

function InfoPanel({ fields, close }: { fields: InfoField[]; close: () => void }) {
  const { t } = useTranslation();
  const depth = useContext(PaymentDepth);
  const dialog = useRef<HTMLDialogElement>(null);
  const [feedback, setFeedback] = useState<{ value: string; message: string }>();
  useLayoutEffect(() => {
    const node = dialog.current!;
    node.showModal();
    depth?.(n => n + 1);
    return () => { node.close(); depth?.(n => n - 1); };
  }, [depth]);
  async function copy(value: string) {
    try {
      await navigator.clipboard.writeText(value);
      setFeedback({ value, message: 'copied' });
    } catch { setFeedback({ value, message: 'helpCopyManual' }); }
  }
  return createPortal(<dialog className="result-info" ref={dialog} aria-label={t('resultInformation')}
    onCancel={close} onKeyDown={e => e.stopPropagation()} onClick={e => { if (e.target === e.currentTarget) close(); }}>
    <div><header><h2>{t('resultInformation')}</h2>
      <button type="button" data-payment-back onClick={close} aria-label={t('resultClose')}>×</button></header>
      {fields.map(({ label, value, copy: canCopy, href }, i) => value && <section key={i}>
        <span>{label}</span>
        {canCopy && <button type="button" aria-label={t('resultCopy', { field: label })} onClick={() => void copy(value)}>
          <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" aria-hidden="true">
            <rect x="8" y="8" width="12" height="13" rx="2"/><path d="M15 5V4a1 1 0 0 0-1-1H4a1 1 0 0 0-1 1v11a1 1 0 0 0 1 1h1"/>
          </svg>
        </button>}
        <bdi>{value}</bdi>
        {href && <a href={href} target="_blank" rel="noreferrer">{t('resultExplorer')} ↗</a>}
        {feedback?.value === value && <small role="status">{t(feedback.message)}</small>}
      </section>)}
    </div>
  </dialog>, document.body);
}

export function TransactionInfo({ reference, request, fields = [] }: {
  reference: string; request?: boolean; fields?: InfoField[];
}) {
  const { t } = useTranslation();
  const { session } = useAuth();
  const location = useLocation();
  const [open, show] = useState(false);
  const from = location.pathname === '/pay' ? (request ? '/pay' : '/transfers/' + reference) :
    location.pathname + location.search;
  return <div className="result-links">
    <button type="button" aria-haspopup="dialog" onClick={() => show(true)}>{t('resultInformation')}<span aria-hidden="true">›</span></button>
    {session.credential && <Link to="/settings/help" state={{
      from, reference, request, generation: session.generation,
      returnState: location.pathname === '/pay' ? undefined : location.state,
    }}>{t('helpTitle')}</Link>}
    {open && <InfoPanel fields={[{ label: t(request ? 'recordsRequest' : 'entryBusinessId'), value: reference, copy: true }, ...fields]}
      close={() => show(false)}/>}
  </div>;
}
