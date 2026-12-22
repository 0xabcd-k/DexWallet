import { useEffect, useState } from 'react';
import { Button } from 'antd';
import { decodeData } from '@dexwallet/api-client';
import type { WithdrawalData, WithdrawalQueueData, WithdrawalQueueItem } from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { QueueBack, useQueueFocus } from './queue-focus';
import { Failure, useAuth } from './auth';

const tonUSDT = 'ton-testnet:usdt:0:f418a04cf196ebc959366844a6cdf53a6fd6fff1eadafc892f05210bba31593e';
const tonNative = 'ton-testnet:ton';
const nileUSDT = 'tron-nile:usdt:TYGk3YPGFa7ZLhXfDBd5QzN9Ms9DmPC9tn';
const nileTRX = 'tron-nile:trx';
const testUSDTPrefix = 'solana-devnet:usdt:';
function payoutSymbol(order: WithdrawalData) {
  if (order.assetId === tonNative) return 'TON';
  if (order.assetId === nileUSDT || order.assetId === tonUSDT) return 'USDT';
  if (order.assetId === nileTRX) return 'TRX';
  if (order.assetId === 'base-sepolia:eth') return 'ETH';
  if (order.assetId?.startsWith(testUSDTPrefix)) return 'USDT';
  if (order.assetId === 'solana-devnet:usdc' || order.assetId === 'base-sepolia:usdc') return 'USDC';
  return !order.assetId || order.assetId === 'solana-devnet:sol' ? 'SOL' : order.assetId;
}

export function Withdrawals() {
  const { client } = useAuth();
  const { t } = useTranslation();
  const { idx } = useQueueFocus(1);
  const [page, setPage] = useState<WithdrawalQueueData>();
  const [before, setBefore] = useState('');
  const [revision, setRevision] = useState(0);
  const [selected, setSelected] = useState<WithdrawalQueueItem>();
  const [reason, setReason] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  const [result, setResult] = useState('');

  useEffect(() => {
    const controller = new AbortController();
    setPage(undefined);
    setSelected(undefined);
    setReason('');
    setError(undefined);
    client.request('/withdrawals?' + (idx ? 'focusIdx=' + encodeURIComponent(idx) : 'before=' + encodeURIComponent(before)), decodeData<WithdrawalQueueData>, { signal: controller.signal })
      .then(p => { if (!controller.signal.aborted) { setPage(p); if (idx && p.items[0]?.order.idx === idx) setSelected(p.items[0]); } }, e => { if (!controller.signal.aborted) setError(e); });
    return () => controller.abort();
  }, [client, before, revision, idx]);

  async function review(decision: 'approve' | 'reject' | 'ordinary_failure' | 'platform_fault') {
    if (!selected || busy) return;
    setBusy(true);
    setError(undefined);
    try {
      const path = '/withdrawals/' + encodeURIComponent(selected.order.idx) + '/review';
      const r = await client.request(path, decodeData<WithdrawalData>, { method: 'POST', body: { decision, reason } });
      setResult(r.idx + ' · ' + t('boWd_' + r.status));
      setRevision(n => n + 1);
    } catch (e) { setError(e); }
    finally { setBusy(false); }
  }

  const base = selected?.order.assetId === 'base-sepolia:eth' || selected?.order.assetId === 'base-sepolia:usdc';
  const nile = selected?.order.assetId === nileTRX || selected?.order.assetId === nileUSDT;
  const ton = selected?.order.assetId === tonNative;
  const jetton = selected?.order.assetId === tonUSDT;
  const gas = ton || jetton ? 'TON' : nile ? 'TRX' : base ? 'ETH' : 'SOL';
  const failed = selected?.order.status === 'failure_review';
  return <section className="desktop-page">
    <h1>{t('boWd')}</h1>{idx && <QueueBack/>}
    {page?.items.map(r => <article key={r.order.idx}>
      <strong>{r.order.idx}</strong> · {r.userIdx} · ${r.order.totalUsd} · {r.order.status === 'failure_review' ? t('boWdFailureReview') : r.order.netQuantity + ' ' + payoutSymbol(r.order)}
      <Button disabled={busy} onClick={() => { setSelected(r); setReason(''); setResult(''); }}>{t('boRewardOpen')}</Button>
    </article>)}
    {page?.items.length === 0 && <p>{t('boRewardEmpty')}</p>}
    {page?.nextCursor && <Button disabled={busy} onClick={() => setBefore(page.nextCursor!)}>{t('boNext')}</Button>}
    {!idx && before && <Button disabled={busy} onClick={() => setBefore('')}>{t('boRewardFirst')}</Button>}
    <Button disabled={busy} onClick={() => setRevision(n => n + 1)}>{t('boRewardRefresh')}</Button>
    {selected && <section>
      <h2>{selected.order.idx}</h2>
      <p>{ton || jetton ? 'TON Testnet' : nile ? 'TRON Nile' : base ? 'Base Sepolia' : 'Solana Devnet'} · {selected.order.recipient}</p>
      {(jetton || selected.order.assetId === nileUSDT || selected.order.assetId?.startsWith(testUSDTPrefix)) && <p>{selected.order.assetId}</p>}
      <p>{t(failed ? 'boWdOriginal' : 'boWdHeld')} · ${selected.order.totalUsd} · {t(ton ? 'boWdTonSent' : 'boWdNet')} · {failed ? '0' : selected.order.netQuantity} {payoutSymbol(selected.order)}</p>
      {ton && !failed && <p>{t('boWdTonGain')} · {selected.order.estimatedGainTon} TON</p>}
      {jetton && !failed && /[1-9]/.test(selected.order.estimatedStorageTon ?? '') && <p>{t(selected.order.jettonReceipt === 'first' ? 'boWdFirstStorage' : 'boWdStorage')} · {selected.order.estimatedStorageTon} TON · ${selected.order.estimatedStorageUsd}</p>}
      <p>{t(jetton ? 'boWdStorageCap' : base || nile || ton ? 'boWdFeeCap' : 'boWdFee')} · {selected.order.feeQuantity} {gas} · ${selected.order.feeUsd}</p>
      {failed ? <><p>{t('boWdActualFee')} · {selected.order.failureActualFeeQuantity} {gas} · ${selected.order.failureActualFeeUsd}</p>
        <p>{t('boWdFeeHeld')} · ${selected.order.failureHeldUsd} · {t('boWdReturned')} · ${selected.order.failureReturnedUsd}</p>
        <a href={ton || jetton ? 'https://testnet.tonviewer.com/transaction/' + selected.order.tonReceiptHash : nile ? 'https://nile.tronscan.org/#/transaction/' + selected.order.txSignature : base ? 'https://sepolia.basescan.org/tx/' + selected.order.txSignature : 'https://explorer.solana.com/tx/' + encodeURIComponent(selected.order.txSignature!) + '?cluster=devnet'} target="_blank" rel="noreferrer">{ton || jetton ? selected.order.tonReceiptHash : selected.order.txSignature}</a></> :
        <p>{selected.riskVersion} · {selected.riskReason}</p>}
      <label>{t('boWdReason')}<input maxLength={512} value={reason} onChange={e => setReason(e.target.value)}/></label>
      <Button disabled={busy || !reason.trim()} onClick={() => void review(failed ? 'ordinary_failure' : 'approve')}>{t(failed ? 'boWdOrdinary' : 'boWdApprove')}</Button>
      <Button disabled={busy || !reason.trim()} onClick={() => void review(failed ? 'platform_fault' : 'reject')}>{t(failed ? 'boWdPlatform' : 'boWdReject')}</Button>
    </section>}
    {result && <p role="status">{result}</p>}
    {error !== undefined && <Failure error={error}/>}
  </section>;
}
