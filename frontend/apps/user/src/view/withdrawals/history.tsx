import { useEffect, useState } from 'react';
import { Button } from 'antd-mobile';
import { useTranslation } from '@dexwallet/i18n';
import type { WithdrawalData } from '@dexwallet/api-contract/platform';
import { nativeTonAsset, testJettonAsset, testJettonMaster } from '../../app/native/chain-transfer/ton-deposit-asset';
import { nileDepositUSDTContract } from '../../api/tron-assets';
import { jettonSuccessRule, withdrawalNileUSDT, withdrawalNileTRX, withdrawalBaseETH, withdrawalBaseUSDC, withdrawalHistory } from '../../api/withdrawals';
import { solanaAssetSymbol, solanaTestUSDTPrefix } from '../../api/solana-assets';
import { Failure } from '../../auth/context';

export function withdrawalSymbols(row: WithdrawalData) {
  const jetton = row.assetId === testJettonAsset;
  const ton = row.assetId === nativeTonAsset;
  const nileToken = row.assetId === withdrawalNileUSDT;
  const nile = nileToken || row.assetId === withdrawalNileTRX;
  const token = row.assetId === withdrawalBaseUSDC;
  const base = token || row.assetId === withdrawalBaseETH;
  const symbol = jetton ? 'USDT' : ton ? 'TON' : nileToken ? 'USDT' : nile ? 'TRX' : token ? 'USDC' : base ? 'ETH' : solanaAssetSymbol(row.assetId);
  const gas = ton || jetton ? 'TON' : nile ? 'TRX' : base ? 'ETH' : 'SOL';
  return { symbol, gas, jetton, ton, nileToken, nile, token, base };
}

export function WithdrawalReceipt({ row, showTotal = true }: { row: WithdrawalData; showTotal?: boolean }) {
  const {t}=useTranslation();
  const { symbol, gas, jetton, ton, nileToken, nile, token, base } = withdrawalSymbols(row);
  const released = ['requote', 'cancelled', 'expired', 'rejected'].includes(row.status);
  const storageTon = row.status === 'completed' ? row.actualStorageTon : row.estimatedStorageTon;
  const storageUsd = row.status === 'completed' ? row.actualStorageUsd : row.estimatedStorageUsd;
  const failed = row.status === 'failure_review' || row.status === 'failed';
  return <article><p>{t(jetton ? 'wdTonUSDTNetwork' : ton ? 'wdTonNetwork' : nileToken ? 'wdNileUsdtNetwork' : nile ? 'wdNileNetwork' : token ? 'wdBaseUsdcNetwork' : base ? 'wdBaseNetwork' : 'wdNetwork', {symbol})} · {t('wd_' + row.status, {symbol})}</p>
    <dl><dt className="wd-address-label">{t('wdRecipient')}</dt><dd className="chain-address">{row.recipient}</dd>
      {row.firstReceiptFeeUsd && row.status === 'quoted' && <><dt>{t(!base && !nile && !ton && !jetton ? 'wdFirstReceiptRent' : 'wdFirstReceiptGas')}</dt><dd>${row.firstReceiptFeeUsd}</dd></>}
      {row.actualAtaFundingUsd !== undefined && <>{/[1-9]/.test(row.actualAtaFundingUsd) && <><dt>{t('wdActualRent')}</dt><dd>${row.actualAtaFundingUsd}</dd></>}
        <dt>{t('wdCharged')}</dt><dd>${row.chargedUsd}</dd><dt>{t('wdReturned')}</dt><dd>${row.returnedUsd}</dd></>}
      {row.outsideAccountFundingSol && row.outsideAccountFundingSol !== '0' && <><dt>{t('wdOutsideAccountFunding')}</dt><dd>{row.outsideAccountFundingSol} SOL</dd></>}
      {row.outsideFeeBudgetQuantity && row.outsideFeeBudgetQuantity !== '0' && <><dt>{t('wdOutsideBudget')}</dt><dd>{row.outsideFeeBudgetQuantity} {gas}</dd></>}
      {row.orderRoundingUsd && row.orderRoundingUsd !== '0' && <><dt>{t('wdOrderRounding')}</dt><dd>${row.orderRoundingUsd}</dd></>}
      {showTotal && <><dt>{t('wdTotal')}</dt><dd>${row.totalUsd}</dd></>}
      <dt>{t(jetton ? 'wdJettonBudget' : base || nile || ton ? 'wdBaseFeeCap' : 'wdFee')}</dt><dd>{row.feeQuantity} {gas} · ${row.feeUsd}</dd>
      <dt>{t(released ? 'wdQuotedNet' : ton ? 'wdTonSent' : failed || row.status === 'completed' ? 'wdActualNet' : 'wdNet', {symbol})}</dt><dd className="wd-net">{failed ? '0' : row.netQuantity} {symbol}</dd>
      {ton && !failed && <><dt>{t(row.status === 'completed' ? 'wdTonActualGain' : 'wdTonGain')}</dt><dd>{row.actualGainTon ?? row.estimatedGainTon} TON</dd>
        <dt>{t(row.status === 'completed' ? 'wdTonActualRecipientFee' : 'wdTonRecipientFee')}</dt><dd>{row.actualRecipientFeeTon ?? row.estimatedRecipientFeeTon} TON</dd></>}
      {jetton && !failed && /[1-9]/.test(storageTon ?? '') && <><dt>{t(row.status === 'completed' ? 'wdJettonActualStorage' : row.jettonReceipt === 'first' ? 'wdJettonFirstFunding' : 'wdJettonFunding')}</dt>
        <dd>{storageTon} TON · ${storageUsd}</dd></>}
      {(base || nile || ton || jetton) && !failed && <><dt>{t(ton ? 'wdTonPlatformFee' : 'wdBaseEstimate')}</dt><dd>{row.estimatedFeeQuantity} {gas}</dd>
        {row.status === 'completed' ? <><dt>{t('wdActualFee')}</dt><dd>{row.actualFeeQuantity} {gas}</dd>
          <dt>{t('wdCharged')}</dt><dd>${row.chargedUsd}</dd><dt>{t('wdReturned')}</dt><dd>${row.returnedUsd}</dd></>
          : <><dt>{t('wdBaseDebit')}</dt><dd>${row.estimatedDebitUsd}</dd></>}</>}
      {failed && <>
        <dt>{t('wdActualFee')}</dt><dd>{row.failureActualFeeQuantity} {gas} · ${row.failureActualFeeUsd}</dd>
        <dt>{t('wdReturned')}</dt><dd>${row.failureReturnedUsd}</dd>
        <dt>{t('wdFeeHold')}</dt><dd>${row.failureHeldUsd}</dd>
        <dt>{t('wdUserFee')}</dt><dd>${row.failureUserFeeUsd}</dd>
        {row.failureDecision && <><dt>{t('wdPlatformCost')}</dt><dd>${row.failurePlatformCostUsd}</dd>
          {row.failurePlatformWasteUsd && row.failurePlatformWasteUsd !== '0' && <><dt>{t('wdPlatformWaste')}</dt><dd>${row.failurePlatformWasteUsd}</dd></>}
          {row.failurePlatformStorageUsd && row.failurePlatformStorageUsd !== '0' && <><dt>{t('wdPlatformStorageCost')}</dt><dd>${row.failurePlatformStorageUsd}</dd></>}
          {row.failureOutsideAuthorizationUsd && row.failureOutsideAuthorizationUsd !== '0' && <><dt>{t('wdOutsideAuthorization')}</dt><dd>${row.failureOutsideAuthorizationUsd}</dd></>}
          {row.failureRoundingUsd && row.failureRoundingUsd !== '0' && <><dt>{t('wdRounding')}</dt><dd>${row.failureRoundingUsd}</dd></>}
          <dt>{t('wdOutcome')}</dt><dd>{t('wd_' + row.failureDecision)}</dd></>}
      </>}
      <dt>{t('depositRate')}</dt><dd>1 {symbol} = ${row.usdPerCoin} · {t(row.rateSource === 'kraken' ? 'depositSourceKraken' : 'depositSourceTest')}</dd>
      {nileToken && <><dt>{t('wdTokenContract')}</dt><dd className="chain-address">{nileDepositUSDTContract}</dd>
        <dt>{t('wdEstimatedEnergy')}</dt><dd>{row.estimatedEnergyTrx} TRX</dd>
        <dt>{t('wdEstimatedBandwidth')}</dt><dd>{row.estimatedBandwidthTrx} TRX</dd></>}
      {jetton && <><dt>{t('wdTokenContract')}</dt><dd className="chain-address">{testJettonMaster}</dd></>}
      {!jetton && !nile && symbol === 'USDT' && <><dt>{t('solTokenMint')}</dt><dd className="chain-address">{row.assetId.slice(solanaTestUSDTPrefix.length)}</dd></>}
      {!ton && symbol !== 'TRX' && symbol !== 'ETH' && symbol !== 'SOL' && <><dt>{t('wdGasRate')}</dt><dd>1 {gas} = ${row.gasUsdPerCoin}</dd></>}
      <dt>{t('wdOrder')}</dt><dd>{row.idx}</dd>
      {(ton || jetton) && row.tonReceiptHash && <><dt>{t(failed ? 'wdTonFailedTx' : 'wdTonReceipt')}</dt><dd className="chain-address"><a href={'https://testnet.tonviewer.com/transaction/' + row.tonReceiptHash} target="_blank" rel="noreferrer">{row.tonReceiptHash}</a></dd></>}
      {(ton || jetton) && row.txSignature && <><dt>{t('wdTonBodyHash')}</dt><dd className="chain-address">{row.txSignature}</dd></>}
      {!ton && !jetton && row.txSignature && <><dt>{t('wdSignature')}</dt><dd className="chain-address"><a href={nile ? 'https://nile.tronscan.org/#/transaction/' + row.txSignature : base ? 'https://sepolia.basescan.org/tx/' + row.txSignature : 'https://explorer.solana.com/tx/' + row.txSignature + '?cluster=devnet'} target="_blank" rel="noreferrer">{row.txSignature}</a></dd></>}</dl>
    {jetton && row.status === 'quoted' && <p>{t(row.storageFundingRule === jettonSuccessRule ? 'wdJettonSuccessConsent' : 'wdJettonRequote')}</p>}
    {jetton && row.storageFundingRule === jettonSuccessRule && row.status === 'quoted' && /[1-9]/.test(row.estimatedStorageTon ?? '') && <p>{t('wdJettonStorageConsent')}</p>}
    {row.failureFeeRule && row.status === 'quoted' && <p>{t(ton ? 'wdTonConsent' : base || nile || jetton ? 'wdBaseConsent' : 'wdFailureTerms', {symbol, gas, cap: row.feeQuantity, usd: row.feeUsd})}</p>}
    {ton && row.tonRecipientState !== 'active' && row.status === 'quoted' && <p>{t('wdTonDeploy')}</p>}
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
