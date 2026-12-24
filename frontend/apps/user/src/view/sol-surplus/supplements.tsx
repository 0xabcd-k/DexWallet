import { useEffect, useRef, useState } from 'react';
import { Button } from 'antd-mobile';
import { useTranslation } from '@dexwallet/i18n';
import { displayBase } from '../../app/native/chain-transfer/base-surplus';
import { Failure } from '../../auth/context';
import { displayQuantity } from '../../app/native/chain-transfer/sol-surplus';
import { fromNano } from '@ton/ton';
import { testJettonAsset } from '../../app/native/chain-transfer/ton-deposit-asset';
import { basePair, tonPair, confirmSupplement, listSupplements, type SupplementItem } from '../../app/native/chain-transfer/receipt-supplement';

export function SupplementReceipts({ userIdx, id, wallet, asset }: { userIdx: string; id: string; wallet: string; asset: string }) {
  const { t } = useTranslation();
  const [result, setResult] = useState<{ items: SupplementItem[]; hasMore: boolean }>();
  const [page, setPage] = useState(1);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  const [refresh, setRefresh] = useState(false);
  const active = useRef<AbortController | null>(null);
  useEffect(() => () => active.current?.abort(), []);

  async function run(next: number, item?: SupplementItem) {
    if (active.current || (item && refresh)) return;
    const ctl = new AbortController();
    active.current = ctl;
    setBusy(true);
    setError(undefined);
    try {
      if (item) {
        // An interrupted response can hide a completed allocation. Re-read before another signature.
        setRefresh(true);
        const accepted = await confirmSupplement(userIdx, id, wallet, asset, item, ctl.signal);
        setResult(current => current && { ...current, items: current.items.map(r => r.proposalIdx === item.proposalIdx ? accepted : r) });
      } else {
        setResult(await listSupplements(userIdx, id, wallet, asset, next, ctl.signal));
        setPage(next);
      }
      setRefresh(false);
    } catch (e) {
      if (!ctl.signal.aborted) setError(e);
    } finally {
      active.current = null;
      if (!ctl.signal.aborted) setBusy(false);
    }
  }

  function quantity(item: SupplementItem, atoms: string) {
    if (basePair(item)) return displayBase(atoms, asset);
    if (tonPair(item)) return asset === testJettonAsset ? fromNano(BigInt(atoms) * 1000n) + ' USDT' : fromNano(BigInt(atoms)) + ' TON';
    return displayQuantity(atoms, asset);
  }

  function identity(item: SupplementItem) {
    if (basePair(item)) return item.contract && <><dt>{t('surplusContract')}</dt><dd>{item.contract}</dd></>;
    if (tonPair(item)) return <>
      {item.master && <><dt>{t('surplusJettonMaster')}</dt><dd>{item.master}</dd></>}
      {item.memo && <><dt>{t('supplementMemo')}</dt><dd>{item.memo}</dd></>}
    </>;
    return item.mint && <><dt>{t('surplusMint')}</dt><dd>{item.mint}</dd></>;
  }

  function payment(item: SupplementItem, which: 'first' | 'second') {
    const part = item[which];
    return <>{quantity(item, part.atoms)}<br/>{'txHash' in part ? part.txHash : part.signature + ' · #' + part.instruction}
      {basePair(item) && item.contract && ' · ' + t('surplusLog') + ' ' + item[which].logIndex}</>;
  }

  return <>
    <Button color={result ? 'default' : 'primary'} loading={busy} disabled={busy} onClick={() => run(page)}>
      {t(result ? 'supplementRefresh' : 'supplementRead')}
    </Button>
    {error !== undefined && <Failure error={error}/>}
    {refresh && !busy && <p role="alert">{t('surplusCheckFirst')}</p>}
    {result?.items.length === 0 && <p role="status">{t('supplementEmpty')}</p>}
    {result?.items.map(item => <article key={item.proposalIdx}>
      <h2>{t(item.confirmed ? 'supplementConfirmed' : 'supplementPending')}</h2>
      <dl>
        <dt>{t('supplementMerchant')}</dt><dd>{item.merchantIdx}</dd>
        <dt>{t('supplementRequest')}</dt><dd>{item.requestIdx}</dd>
        <dt>{t('surplusCollector')}</dt><dd>{item.collector}</dd>
        {identity(item)}
        <dt>{t('supplementFirst')}</dt><dd>{payment(item, 'first')}</dd>
        <dt>{t('supplementSecond')}</dt><dd>{payment(item, 'second')}</dd>
        <dt>{t('supplementTotal')}</dt><dd>{quantity(item, item.totalAtoms)}</dd>
      </dl>
      {!item.confirmed && <Button block color="primary" disabled={busy || refresh} onClick={() => run(page, item)}>{t('supplementConfirm')}</Button>}
    </article>)}
    {result && (page > 1 || result.hasMore) && <div className="asset-actions">
      <Button disabled={busy || page === 1} onClick={() => run(page - 1)}>{t('surplusPrev')}</Button>
      <Button disabled={busy || !result.hasMore} onClick={() => run(page + 1)}>{t('pendingDepositNext')}</Button>
    </div>}
  </>;
}
