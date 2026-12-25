import { useEffect, useRef, useState } from 'react';
import { Button } from 'antd-mobile';
import { useTranslation } from '@dexwallet/i18n';
import type { SolShortfallItem, BaseShortfallItem } from '@dexwallet/api-contract/platform';
import { Failure } from '../../auth/context';
import { solanaAssetSymbol } from '../../api/solana-assets';
import { displayQuantity, displaySOL } from '../../app/native/chain-transfer/sol-surplus';
import { approveShortfall, quoteShortfall, readShortfalls, shortfallAmounts } from '../../app/native/chain-transfer/sol-shortfall';

import { baseDepositETH, baseDepositUSDC, baseUSDCContract } from '../../app/native/chain-transfer/base-deposit-asset';
import { displayBase, displayETH } from '../../app/native/chain-transfer/base-surplus';
import { approveBaseShortfall, quoteBaseShortfall, readBaseShortfalls } from '../../app/native/chain-transfer/base-shortfall';

type Item = SolShortfallItem | BaseShortfallItem;
function baseItem(item: Item): item is BaseShortfallItem {
  return item.assetId === baseDepositETH || item.assetId === baseDepositUSDC;
}

export function ActiveShortfalls({ userIdx, id, wallet, asset }: { asset: string; userIdx: string; id: string; wallet: string }) {
  const { t } = useTranslation();
  const base = asset === baseDepositETH || asset === baseDepositUSDC;
  const display = base ? displayBase : displayQuantity;
  const read = base ? readBaseShortfalls : readShortfalls;
  const [result, setResult] = useState<Awaited<ReturnType<typeof read>>>();
  const [page, setPage] = useState(1);
  const [quote, setQuote] = useState<Item>();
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

  async function run(next: number, item?: Item, consent?: Item) {
    if (active.current) return;
    const ctl = new AbortController();
    active.current = ctl;
    setBusy(true);
    setExpired(false);
    setError(undefined);
    setQuote(undefined);
    try {
      if (!item) {
        setResult(await read(userIdx, id, wallet, asset, next, ctl.signal));
        setPage(next);
      } else if (consent) {
        // Require a fresh read after losing the response to a signature.
        setResult(undefined);
        const accepted = baseItem(item) && baseItem(consent)
          ? await approveBaseShortfall(userIdx, id, wallet, item, consent, ctl.signal)
          : await approveShortfall(userIdx, id, wallet, item, consent, ctl.signal);
        if (result) setResult({ ...result, items: result.items.map(r => r.attemptIdx === accepted.attemptIdx ? accepted : r) });
      } else if (result) {
        setQuote(baseItem(item)
          ? await quoteBaseShortfall(userIdx, { ...result.access, assetId: asset }, item, ctl.signal)
          : await quoteShortfall(userIdx, result.access, item, ctl.signal));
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
      const amounts = baseItem(item) ? { total: item.totalAtoms, first: item.firstAtoms, due: item.dueAtoms, instruction: item.firstInstruction } : shortfallAmounts(item, asset);
      const mint = baseItem(item) ? asset === baseDepositUSDC ? baseUSDCContract : undefined : item.mint;
      const q = quote?.attemptIdx === item.attemptIdx ? quote : undefined;
      return <article key={item.attemptIdx}>
        <h3>{t('shortfall_' + item.state)}</h3>
        <dl>
          <dt>{t('supplementMerchant')}</dt><dd>{item.merchantIdx}</dd>
          <dt>{t('supplementRequest')}</dt><dd>{item.requestIdx}</dd>
          <dt>{t('surplusCollector')}</dt><dd>{item.collector}</dd>
          {mint && <>
            <dt>{t(base ? 'surplusContract' : 'surplusMint')}</dt><dd className="chain-address">{mint}</dd>
            <dt>{t(base ? 'baseShortfallLog' : 'shortfallInstruction')}</dt><dd>{amounts.instruction}</dd>
          </>}
          <dt>{t('shortfallTotal')}</dt><dd>{display(amounts.total, asset)}</dd>
          <dt>{t('supplementFirst')}</dt><dd>{display(amounts.first, asset)}<br/>{item.firstSignature}</dd>
          <dt>{t('shortfallDue')}</dt><dd>{display(amounts.due, asset)}</dd>
          <dt>{t('shortfallDeadline')}</dt><dd>{new Date(item.expiresAt * 1000).toLocaleString()}</dd>
          <dt>{t('shortfallPrior')}</dt><dd>{item.priorUsd} USD</dd>
          {item.txSignature && <><dt>{t('shortfallTx')}</dt><dd>{item.txSignature}</dd></>}
          {['failed', 'applied', 'unapplied'].includes(item.state) && <><dt>{t('shortfallCharged')}</dt><dd>{item.chargedUsd} USD</dd></>}
        </dl>
        {item.state === 'ready' && !q && <Button block disabled={busy} onClick={() => run(page, item)}>{t('shortfallQuote')}</Button>}
        {q && <div className="surplus-terms">
          <dl>
            {baseItem(q) ? <>
              <dt>{t('baseShortfallGas')}</dt><dd>{displayETH(q.feeCapWei!)}</dd>
              {asset === baseDepositUSDC && <><dt>USDC/USD</dt><dd>{q.assetUsd}</dd></>}
              <dt>ETH/USD</dt><dd>{q.ethUsd}</dd>
            </> : <>
            <dt>{t('shortfallGas')}</dt><dd>{displaySOL(q.feeLamports!)}</dd>
            {q.tokenUsd && <><dt>{solanaAssetSymbol(asset)}/USD</dt><dd>{q.tokenUsd}</dd></>}
            <dt>SOL/USD</dt><dd>{q.solUsd}</dd>
            </>}
            <dt>{t('shortfallCap')}</dt><dd>{q.feeUsd} USD</dd>
          </dl>
          <p>{t('shortfall_' + q.responsibility)}</p>
          {base && <p>{t('baseShortfallNote')}</p>}
          {expired ? <p role="alert">{t('surplusExpired')}</p> : q.executionEnabled === true ?
            <Button block color="primary" disabled={busy} onClick={() => run(page, item, q)}>{t('shortfallSign', { amount: display(amounts.due, asset) })}</Button>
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
