import { useEffect, useRef, useState } from 'react';
import { Button } from 'antd-mobile';
import { useTranslation } from '@dexwallet/i18n';
import type { SolShortfallItem } from '@dexwallet/api-contract/platform';
import { Failure } from '../../auth/context';
import { solanaAssetSymbol } from '../../api/solana-assets';
import { displayQuantity, displaySOL } from '../../app/native/chain-transfer/sol-surplus';
import { approveShortfall, quoteShortfall, readShortfalls, shortfallAmounts } from '../../app/native/chain-transfer/sol-shortfall';

export function ActiveShortfalls({ userIdx, id, wallet, asset }: { asset: string; userIdx: string; id: string; wallet: string }) {
  const { t } = useTranslation();
  const [result, setResult] = useState<Awaited<ReturnType<typeof readShortfalls>>>();
  const [page, setPage] = useState(1);
  const [quote, setQuote] = useState<SolShortfallItem>();
  const [busy, setBusy] = useState(false);
  const [expired, setExpired] = useState(false);
  const [error, setError] = useState<unknown>();
  const active = useRef<AbortController | null>(null);
  useEffect(() => () => active.current?.abort(), []);
  useEffect(() => {
    if (!quote) return;
    const timer = window.setTimeout(() => setExpired(true), quote.validUntil! * 1000 - Date.now());
    return () => window.clearTimeout(timer);
  }, [quote]);

  async function run(next: number, item?: SolShortfallItem, consent?: SolShortfallItem) {
    if (active.current) return;
    const ctl = new AbortController();
    active.current = ctl;
    setBusy(true);
    setExpired(false);
    setError(undefined);
    setQuote(undefined);
    try {
      if (!item) {
        setResult(await readShortfalls(userIdx, id, wallet, asset, next, ctl.signal));
        setPage(next);
      } else if (consent) {
        // Require a fresh read after losing the response to a signature.
        setResult(undefined);
        const accepted = await approveShortfall(userIdx, id, wallet, item, consent, ctl.signal);
        if (result) setResult({ ...result, items: result.items.map(r => r.attemptIdx === accepted.attemptIdx ? accepted : r) });
      } else if (result) {
        setQuote(await quoteShortfall(userIdx, result.access, item, ctl.signal));
      }
    } catch (e) {
      if (!ctl.signal.aborted) setError(e);
    } finally {
      active.current = null;
      if (!ctl.signal.aborted) setBusy(false);
    }
  }

  return <>
    <Button block loading={busy} disabled={busy} onClick={() => run(page)}>{t(result ? 'supplementRefresh' : 'shortfallRead')}</Button>
    {error !== undefined && <Failure error={error}/>}
    {result?.items.length === 0 && <p>{t('shortfallEmpty')}</p>}
    {result?.items.map(item => {
      const amounts = shortfallAmounts(item, asset);
      const q = quote?.attemptIdx === item.attemptIdx ? quote : undefined;
      return <article key={item.attemptIdx}>
        <h3>{t('shortfall_' + item.state)}</h3>
        <dl>
          <dt>{t('supplementMerchant')}</dt><dd>{item.merchantIdx}</dd>
          <dt>{t('supplementRequest')}</dt><dd>{item.requestIdx}</dd>
          <dt>{t('surplusCollector')}</dt><dd>{item.collector}</dd>
          {item.mint && <>
            <dt>{t('surplusMint')}</dt><dd className="chain-address">{item.mint}</dd>
            <dt>{t('shortfallInstruction')}</dt><dd>{amounts.instruction}</dd>
          </>}
          <dt>{t('shortfallTotal')}</dt><dd>{displayQuantity(amounts.total, asset)}</dd>
          <dt>{t('supplementFirst')}</dt><dd>{displayQuantity(amounts.first, asset)}<br/>{item.firstSignature}</dd>
          <dt>{t('shortfallDue')}</dt><dd>{displayQuantity(amounts.due, asset)}</dd>
          <dt>{t('shortfallDeadline')}</dt><dd>{new Date(item.expiresAt * 1000).toLocaleString()}</dd>
          <dt>{t('shortfallPrior')}</dt><dd>{item.priorUsd} USD</dd>
          {item.txSignature && <><dt>{t('shortfallTx')}</dt><dd>{item.txSignature}</dd></>}
          {['failed', 'applied', 'unapplied'].includes(item.state) && <><dt>{t('shortfallCharged')}</dt><dd>{item.chargedUsd} USD</dd></>}
        </dl>
        {item.state === 'ready' && !q && <Button block disabled={busy} onClick={() => run(page, item)}>{t('shortfallQuote')}</Button>}
        {q && <div className="surplus-terms">
          <dl>
            <dt>{t('shortfallGas')}</dt><dd>{displaySOL(q.feeLamports!)}</dd>
            {q.tokenUsd && <><dt>{solanaAssetSymbol(asset)}/USD</dt><dd>{q.tokenUsd}</dd></>}
            <dt>SOL/USD</dt><dd>{q.solUsd}</dd>
            <dt>{t('shortfallCap')}</dt><dd>{q.feeUsd} USD</dd>
          </dl>
          <p>{t('shortfall_' + q.responsibility)}</p>
          {expired ? <p role="alert">{t('surplusExpired')}</p> : q.executionEnabled === true ?
            <Button block color="primary" disabled={busy} onClick={() => run(page, item, q)}>{t('shortfallSign', { amount: displayQuantity(amounts.due, asset) })}</Button>
            : <p>{t('shortfallPreview')}</p>}
          <Button block fill="none" disabled={busy} onClick={() => setQuote(undefined)}>{t('surplusCancel')}</Button>
        </div>}
      </article>;
    })}
    {result && (page > 1 || result.hasMore) && <div className="asset-actions">
      <Button disabled={busy || page === 1} onClick={() => run(page - 1)}>{t('surplusPrev')}</Button>
      <Button disabled={busy || !result.hasMore} onClick={() => run(page + 1)}>{t('pendingDepositNext')}</Button>
    </div>}
  </>;
}
