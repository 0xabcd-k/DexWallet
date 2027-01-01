import { useEffect, useRef, useState } from 'react';
import { Link } from 'react-router';
import { ApiError } from '@dexwallet/api-client';
import { formatAmount, useTranslation } from '@dexwallet/i18n';
import { findTransfer } from '../../api/transfers';
import { Failure, useAuth } from '../../auth/context';
import { session } from '../../auth/session';
import { confirmPending, pendingPrefix, readPending, type PendingTransfer } from '../transfers/pending';

function load(owner: string) {
  try { return readPending(localStorage, owner); }
  catch { return null; }
}

export function PendingPayment({ onConfirmed, details }: { details?: boolean; onConfirmed: (idx: string) => void }) {
  const { t } = useTranslation();
  const { session: ticket } = useAuth();
  const owner = `${ticket.credential!.issuer}:${ticket.credential!.idx}`;
  const [saved, setSaved] = useState(() => load(owner));
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();

  const active = useRef(true);
  useEffect(() => {
    active.current = true;
    function changed(event: StorageEvent) {
      if (!event.key || event.key === pendingPrefix + owner) {
        setSaved(load(owner));
        setError(undefined);
      }
    }
    window.addEventListener('storage', changed);
    return () => { active.current = false; window.removeEventListener('storage', changed); };
  }, [owner]);

  async function check(original: PendingTransfer) {
    setBusy(true);
    setError(undefined);
    try {
      const data = await findTransfer(original.requestKey, ticket);
      if (!active.current || !session.matches(ticket)) return;
      confirmPending(localStorage, owner, original, data);
      setSaved(load(owner));
      onConfirmed(data.idx);
    } catch (cause) {
      if (active.current && session.matches(ticket)) setError(cause instanceof ApiError && cause.code === 'NOT_FOUND' ? 'missing' : cause);
    } finally { setBusy(false); }
  }

  if (saved === null) return <p role="alert">{t('paymentStorageUnavailable')}</p>;
  if (!saved) return null;
  return <section className="record-pending" aria-label={t('pendingTransfer')}>
    <strong>{t('pendingTransfer')}</strong>
    <p>{formatAmount(saved.amount, 'USD')} · {t('recipient')} {saved.recipientIdx}</p>
    <details open={!!error}>
      <summary>{t('recordsRequest')}</summary>
      <p>{saved.requestKey}</p>
      <p role="status">{t(error ? 'recordsStillPending' : 'recordsNotPosted')}</p>
    </details>
    {!!error && error !== 'missing' && <Failure error={error}/>}
    <button type="button" disabled={busy} onClick={() => { void check(saved); }}>
      {t(busy ? 'common:loading' : 'recoverTransfer')}
    </button>
    {details && <Link to="/pay">{t('resultDetails')}</Link>}
  </section>;
}
