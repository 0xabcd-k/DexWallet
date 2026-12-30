import { useEffect, useState, type ReactNode } from 'react';
import { useParams } from 'react-router';
import { Button } from 'antd-mobile';
import { useTranslation } from '@dexwallet/i18n';
import { Failure, RequireAuth, useAuth } from '../../auth/context';
import { getBaseOrder } from '../../app/native/chain-transfer/base-deposit';
import { getSolOrder } from '../../app/native/chain-transfer/sol-deposit';
import { getTonOrder } from '../../app/native/chain-transfer/ton-deposit';
import { getTronOrder } from '../../app/native/chain-transfer/tron-deposit';
import { BaseReceipt } from '../chain-transfer/base-deposit';
import { SolReceipt } from '../chain-transfer/sol-deposit';
import { TonReceipt } from '../chain-transfer/ton-deposit';
import { TronReceipt } from '../chain-transfer/tron-deposit';
import { DepositAsset } from './deposit-credit-receipt';

type Reference = { network: string; quoteIdx: string; orderIdx: string };

async function receipt({ network, quoteIdx, orderIdx }: Reference, signal: AbortSignal) {
  if (![quoteIdx, orderIdx].every(value => /^[0-9a-f]{32}$/.test(value)) ||
      (network !== 'solana-devnet' && orderIdx !== quoteIdx)) throw new TypeError('Invalid deposit reference');
  function show(assetId: string, body: ReactNode) {
    if (assetId.split(':')[0] !== network) throw new TypeError('Wrong deposit network');
    return <><strong><DepositAsset assetId={assetId}/></strong>{body}</>;
  }
  switch (network) {
    case 'solana-devnet': {
      const order = await getSolOrder(quoteIdx, signal);
      if (order.orderIdx !== orderIdx) throw new TypeError('Mismatched Solana deposit');
      return show(order.assetId, <SolReceipt order={order}/>);
    }
    case 'base-sepolia': {
      const order = await getBaseOrder(quoteIdx, signal);
      return show(order.assetId, <BaseReceipt order={order}/>);
    }
    case 'tron-nile': {
      const order = await getTronOrder(quoteIdx, signal);
      return show(order.assetId, <TronReceipt order={order}/>);
    }
    case 'ton-testnet': {
      const order = await getTonOrder(quoteIdx, signal);
      return show(order.assetId, <TonReceipt order={order}/>);
    }
    default: throw new TypeError('Unknown deposit network');
  }
}

export default function DepositDetail() {
  const { session } = useAuth();
  const { network = '', quoteIdx = '', orderIdx = '' } = useParams();
  return <RequireAuth><Lookup key={`${session.generation}:${network}:${quoteIdx}:${orderIdx}`}
    network={network} quoteIdx={quoteIdx} orderIdx={orderIdx}/></RequireAuth>;
}

function Lookup({ network, quoteIdx, orderIdx }: Reference) {
  const { t } = useTranslation();
  const [revision, refresh] = useState(0);
  const [content, setContent] = useState<ReactNode>();
  const [error, setError] = useState<unknown>();
  const [busy, setBusy] = useState(true);
  useEffect(() => {
    const controller = new AbortController();
    setBusy(true);
    setError(undefined);
    void receipt({ network, quoteIdx, orderIdx }, controller.signal).then(
      result => { if (!controller.signal.aborted) setContent(result); },
      cause => { if (!controller.signal.aborted) setError(cause); },
    ).finally(() => { if (!controller.signal.aborted) setBusy(false); });
    return () => controller.abort();
  }, [network, quoteIdx, orderIdx, revision]);
  return <section className="history-receipt">
    <p>{t('entryBusinessId')} · {orderIdx}</p>
    {content}
    {!!error && <Failure error={error}/>}
    <Button disabled={busy} onClick={() => refresh(n => n + 1)}>{t(busy ? 'common:loading' : 'wdRefresh')}</Button>
  </section>;
}
