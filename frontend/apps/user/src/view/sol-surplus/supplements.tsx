import { useEffect, useRef, useState } from 'react';
import { Button } from 'antd-mobile';
import { useTranslation } from '@dexwallet/i18n';
import type { SolSupplementItem, SolSupplementListData } from '@dexwallet/api-contract/platform';
import { Failure } from '../../auth/context';
import { displayQuantity } from '../../app/native/chain-transfer/sol-surplus';
import { confirmSupplement, listSupplements } from '../../app/native/chain-transfer/sol-supplement';

export function SupplementReceipts({ userIdx, id, wallet, asset }: { userIdx: string; id: string; wallet: string; asset: string }) {
  const { t } = useTranslation();
  const [result, setResult] = useState<SolSupplementListData>();
  const [page, setPage] = useState(1);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  const [refresh, setRefresh] = useState(false);
  const active = useRef<AbortController | null>(null);
  useEffect(() => () => active.current?.abort(), []);

  async function run(next: number, item?: SolSupplementItem) {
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
        {item.mint && <><dt>{t('surplusMint')}</dt><dd>{item.mint}</dd></>}
        <dt>{t('supplementFirst')}</dt><dd>{displayQuantity(item.first.atoms, asset)}<br/>{item.first.signature} · #{item.first.instruction}</dd>
        <dt>{t('supplementSecond')}</dt><dd>{displayQuantity(item.second.atoms, asset)}<br/>{item.second.signature} · #{item.second.instruction}</dd>
        <dt>{t('supplementTotal')}</dt><dd>{displayQuantity(item.totalAtoms, asset)}</dd>
      </dl>
      {!item.confirmed && <Button block color="primary" disabled={busy || refresh} onClick={() => run(page, item)}>{t('supplementConfirm')}</Button>}
    </article>)}
    {result && (page > 1 || result.hasMore) && <div className="asset-actions">
      <Button disabled={busy || page === 1} onClick={() => run(page - 1)}>{t('surplusPrev')}</Button>
      <Button disabled={busy || !result.hasMore} onClick={() => run(page + 1)}>{t('pendingDepositNext')}</Button>
    </div>}
  </>;
}
