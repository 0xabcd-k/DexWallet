import { useEffect, useState } from 'react';
import { useParams } from 'react-router';
import { Button } from 'antd-mobile';
import { useTranslation } from '@dexwallet/i18n';
import type { WithdrawalData } from '@dexwallet/api-contract/platform';
import { Failure, useAuth } from '../../auth/context';
import { getWithdrawal } from '../../api/withdrawals';
import { WithdrawalReceipt } from './history';

export default function WithdrawalDetail() {
  const { idx = '' } = useParams();
  const { session } = useAuth();
  return <ReceiptLookup key={`${session.generation}:${idx}`} idx={idx} />;
}

function ReceiptLookup({ idx }: { idx: string }) {
  const { t } = useTranslation();
  const [state, setState] = useState<{ row?: WithdrawalData; error?: unknown }>({});
  const [revision, setRevision] = useState(0);

  useEffect(() => {
    const controller = new AbortController();
    void getWithdrawal(idx, controller.signal).then(
      row => { if (!controller.signal.aborted) setState({ row }); },
      error => { if (!controller.signal.aborted) setState({ error }); },
    );
    return () => controller.abort();
  }, [idx, revision]);

  function refresh() {
    setState({});
    setRevision(value => value + 1);
  }

  return <section className="transfer-page" aria-label={t('wdDetail')}>
    {state.row ? <><WithdrawalReceipt row={state.row} /><Button onClick={refresh}>{t('wdRefresh')}</Button></>
      : state.error !== undefined ? <><Failure error={state.error} /><Button onClick={refresh}>{t('common:retry')}</Button></>
      : <p role="status">{t('common:loading')}</p>}
  </section>;
}
