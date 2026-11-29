import { useEffect, useState } from 'react';
import { Button } from 'antd-mobile';
import { useTranslation } from '@dexwallet/i18n';
import type { WithdrawalData } from '@dexwallet/api-contract/platform';
import { withdrawalHistory } from '../../api/withdrawals';
import { solanaAssetSymbol, solanaTestUSDTPrefix } from '../../api/solana-assets';
import { Failure } from '../../auth/context';

export function WithdrawalReceipt({row}:{row:WithdrawalData}) {
  const {t}=useTranslation();
  const symbol = solanaAssetSymbol(row.assetId);
  const failed = row.status === 'failure_review' || row.status === 'failed';
  return <article><p>{t('wdNetwork', {symbol})} · {t('wd_' + row.status, {symbol})}</p>
    <dl><dt>{t('wdRecipient')}</dt><dd className="chain-address">{row.recipient}</dd>
      <dt>{t('wdTotal')}</dt><dd>${row.totalUsd}</dd>
      <dt>{t('wdFee')}</dt><dd>{row.feeQuantity} SOL · ${row.feeUsd}</dd>
      <dt>{t(failed || row.status === 'completed' ? 'wdActualNet' : 'wdNet', {symbol})}</dt><dd>{failed ? '0' : row.netQuantity} {symbol}</dd>
      {failed && <>
        <dt>{t('wdActualFee')}</dt><dd>{row.failureActualFeeQuantity} SOL · ${row.failureActualFeeUsd}</dd>
        <dt>{t('wdReturned')}</dt><dd>${row.failureReturnedUsd}</dd>
        <dt>{t('wdFeeHold')}</dt><dd>${row.failureHeldUsd}</dd>
        <dt>{t('wdUserFee')}</dt><dd>${row.failureUserFeeUsd}</dd>
        {row.failureDecision && <><dt>{t('wdPlatformCost')}</dt><dd>${row.failurePlatformCostUsd}</dd><dt>{t('wdOutcome')}</dt><dd>{t('wd_' + row.failureDecision)}</dd></>}
      </>}
      <dt>{t('depositRate')}</dt><dd>1 {symbol} = ${row.usdPerCoin} · {t(row.rateSource === 'kraken' ? 'depositSourceKraken' : 'depositSourceTest')}</dd>
      {symbol === 'USDT' && <><dt>{t('solTokenMint')}</dt><dd className="chain-address">{row.assetId.slice(solanaTestUSDTPrefix.length)}</dd></>}
      {symbol !== 'SOL' && <><dt>{t('wdGasRate')}</dt><dd>1 SOL = ${row.gasUsdPerCoin}</dd></>}
      <dt>{t('wdOrder')}</dt><dd>{row.idx}</dd>
      {row.txSignature && <><dt>{t('wdSignature')}</dt><dd className="chain-address"><a href={'https://explorer.solana.com/tx/' + row.txSignature + '?cluster=devnet'} target="_blank" rel="noreferrer">{row.txSignature}</a></dd></>}</dl>
    {row.failureFeeRule && row.status === 'quoted' && <p>{t('wdFailureTerms', {cap: row.feeQuantity, usd: row.feeUsd})}</p>}
    {row.reviewReason && <p>{row.reviewReason}</p>}</article>;
}
export function WithdrawalHistory({onOpen,revision=0}:{onOpen?:(row:WithdrawalData)=>void;revision?:number}) {
  const {t}=useTranslation(),[open,setOpen]=useState(false),[before,setBefore]=useState(''),[rev,setRev]=useState(0);
  const [page,setPage]=useState<Awaited<ReturnType<typeof withdrawalHistory>>>(),[error,setError]=useState<unknown>();
  useEffect(()=>{if(!open)return;const c=new AbortController();setPage(undefined);setError(undefined);
    withdrawalHistory(before,c.signal).then(p=>{if(!c.signal.aborted)setPage(p);},e=>{if(!c.signal.aborted)setError(e);});return ()=>c.abort();
  },[open,before,rev,revision]);
  return <><Button block onClick={()=>setOpen(!open)}>{t('wdHistory')}</Button>{open && <>
    {page?.items.map(row=><div key={row.idx}><WithdrawalReceipt row={row}/>{onOpen && <Button onClick={()=>onOpen(row)}>{t('wdOpen')}</Button>}</div>)}
    {page?.items.length===0 && <p>{t('wdEmpty')}</p>}
    {error!==undefined && <Failure error={error}/>}
    {page?.nextCursor && <Button onClick={()=>setBefore(page.nextCursor!)}>{t('loadMoreRecords')}</Button>}
    {before && <Button onClick={()=>setBefore('')}>{t('wdFirst')}</Button>}
    <Button onClick={()=>setRev(rev+1)}>{t('refreshBalances')}</Button>
  </>}</>;
}
