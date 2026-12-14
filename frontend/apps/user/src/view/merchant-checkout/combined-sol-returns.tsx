import { useEffect, useRef, useState } from 'react';
import { Button } from 'antd-mobile';
import { decodeData } from '@dexwallet/api-client';
import type { CombinedSolReturnData, CombinedSolReturnsData } from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { isMerchantTestUsdt, solanaTestUSDTPrefix, solanaDepositUSDC, solanaDepositSOL } from '../../api/solana-assets';
import { userRequest } from '../../api/account';
import { Failure } from '../../auth/context';

const cumulativeFeeRule = 'cumulative_v1';
const successOnlyFeeRule = 'success_only';
const checkout = '/v1/user/merchant-checkout/';

export default function CombinedSolReturns({ shareToken, refresh }: { shareToken: string; refresh: number }) {
  const [items, setItems] = useState<CombinedSolReturnData[]>([]);
  const [error, setError] = useState<unknown>();
  useEffect(() => {
    const controller = new AbortController();
    setError(undefined);
    void userRequest(checkout + 'combined-sol-returns', decodeData<CombinedSolReturnsData>, {
      method: 'POST', body: { shareToken }, signal: controller.signal,
    }).then(data => { if (!controller.signal.aborted) setItems(data.items); })
      .catch(e => { if (!controller.signal.aborted) setError(e); });
    return () => controller.abort();
  }, [shareToken, refresh]);
  if (error !== undefined) return <Failure error={error}/>;
  return items.map(row => <ReturnCase key={row.signature + ':' + row.instruction} row={row} shareToken={shareToken}
    update={next => setItems(previous => previous.map(item => item.signature === next.signature && item.instruction === next.instruction ? next : item))}/>);
}

function ReturnCase({ row, shareToken, update }: { row: CombinedSolReturnData; shareToken: string; update: (next: CombinedSolReturnData) => void }) {
  const { t } = useTranslation();
  const [busy, setBusy] = useState(false), [error, setError] = useState<unknown>();
  const running = useRef(false);
  const knownRule = !row.feeRule || row.feeRule === successOnlyFeeRule || row.feeRule === cumulativeFeeRule;
  const payer = row.responsibility === 'payer';
  const usdc = row.assetId === solanaDepositUSDC;
  const test = isMerchantTestUsdt(row.assetId);
  const token = usdc || test;
  const asset = test ? t('merchantTestUsdt') : usdc ? 'USDC' : 'SOL';
  const amount = test ? row.amountToken : usdc ? row.amountUsdc : row.amountSol;
  const native = (row.assetId ?? solanaDepositSOL) === solanaDepositSOL;
  const [fundingConsent, setFundingConsent] = useState<string>();
  const fundingRequired = token && !!row.fundingCapSol;
  const ready = token
    ? row.feeRule === cumulativeFeeRule && row.fundingCapUsd !== undefined &&
      (fundingRequired ? fundingConsent === row.feeQuoteIdx : row.fundingCapUsd === '0.00')
    : knownRule;
  const [expired, setExpired] = useState(false);
  useEffect(() => {
    const remaining = (row.expiresAt ?? 0) - Date.now();
    setExpired(remaining <= 0);
    if (remaining > 0) {
      const timer = setTimeout(() => setExpired(true), remaining);
      return () => clearTimeout(timer);
    }
  }, [row.expiresAt]);
  async function submit(authorize: boolean) {
    if (running.current || !payer || !row.refundAddress) return;
    if (authorize && (!ready || row.state !== 'needs_consent' || !row.feeQuoteIdx || row.feeCapUsd === undefined || (row.expiresAt ?? 0) <= Date.now())) return;
    running.current = true; setBusy(true); setError(undefined);
    try {
      const next = await userRequest(checkout + (authorize ? 'authorize-combined-sol-return' : 'quote-combined-sol-return'), decodeData<CombinedSolReturnData>, {
        method: 'POST', body: { shareToken, signature: row.signature, instruction: row.instruction,
          ...(authorize && { feeQuoteIdx: row.feeQuoteIdx, feeCapUsd: row.feeCapUsd, ...(token && { fundingCapUsd: row.fundingCapUsd }), ...(row.feeRule && { feeRule: row.feeRule }) }) },
      });
      if (next.signature !== row.signature || next.instruction !== row.instruction || next.refundAddress !== row.refundAddress ||
        next.assetId !== row.assetId || next.amountToken !== row.amountToken || next.amountUsdc !== row.amountUsdc || next.amountSol !== row.amountSol || next.responsibility !== 'payer' || !next.feeQuoteIdx || next.feeCapUsd === undefined ||
        (token && (next.feeRule !== cumulativeFeeRule || next.fundingCapUsd === undefined)) ||
        (authorize && (next.fundingCapUsd !== row.fundingCapUsd || next.fundingCapSol !== row.fundingCapSol ||
          next.feeQuoteIdx !== row.feeQuoteIdx || next.feeCapUsd !== row.feeCapUsd ||
          (next.feeRule ?? successOnlyFeeRule) !== (row.feeRule ?? successOnlyFeeRule) ||
          !['authorized','signed','returned'].includes(next.state)))) {
        throw new Error('Unexpected Solana return receipt');
      }
      update(next);
    } catch (e) { setError(e); }
    finally { running.current = false; setBusy(false); }
  }
  if (!amount || (!native && !token)) {
    return <Failure error={new Error('Unexpected refund asset')}/>;
  }
  return <section>
    <h3>{token ? t('lateTokenTitle', { asset }) : t('lateSolTitle')} · {amount} {asset}</h3>
    {test && <p className="chain-address">{row.assetId?.slice(solanaTestUSDTPrefix.length)}</p>}
    <p role="status">{t('lateSol_' + row.state)}</p>
    <p className="chain-address">{t('lateSolIncoming')} · {row.signature} #{row.instruction}</p>
    {row.refundAddress && <p className="chain-address">{t('lateSolAddress')} · {row.refundAddress}</p>}
    {row.responsibility && <p>{t('lateSolFee_' + row.responsibility)}</p>}
    {row.usdPerSol && <p>1 SOL = {row.usdPerSol} USD · {t('lateSolCap')} {row.feeCapUsd} USD</p>}
    {row.feeSol && <p>{t('transferFee')} · {row.feeSol} SOL</p>}
    {payer && row.feeRule === cumulativeFeeRule && <p>{t('lateSolCumulative', { cap: row.feeCapUsd })}</p>}
    {row.priorPayerFeeSol && <p>{t('lateSolPriorTotal')} · {row.priorPayerFeeSol} SOL</p>}
    {row.remainingFeeSol && <p>{t('lateSolRemainingFee')} · {row.remainingFeeSol} SOL</p>}
    {fundingRequired && row.state !== 'returned' && <p>{t('lateTokenFunding', { asset, sol: row.fundingCapSol, cap: row.fundingCapUsd })}</p>}
    {row.fundedSol !== undefined && <p>{t('lateTokenFunded', { sol: row.fundedSol, charged: row.chargedFundingUsd })}</p>}
    {row.chargedUsd !== undefined && <p>{token ? t('lateTokenGasCharged') : t('lateSolCharged')} · {row.chargedUsd} USD</p>}
    {row.priorAttempts?.map(a => <p key={a.signature} className="chain-address">{t('lateSolPrior_' + a.outcome)} · {a.signature}<br/>
      {t('transferFee')} · {a.networkFeeSol} SOL {a.feeBearer !== 'none' && t('lateSolPriorFee_' + a.feeBearer)}</p>)}
    {row.returnSignature && <p className="chain-address">{t('lateSolOutgoing')} · {row.returnSignature}</p>}
    {error !== undefined && <Failure error={error}/>}
    {payer && ['needs_consent', 'authorized'].includes(row.state) && <>
      <Button disabled={busy} onClick={() => void submit(false)}>{t('lateSolQuote')}</Button>
      {row.state === 'needs_consent' && row.feeQuoteIdx && row.feeCapUsd !== undefined && <>
        {fundingRequired && <label><input type="checkbox" checked={fundingConsent === row.feeQuoteIdx} disabled={busy || expired}
          onChange={e => setFundingConsent(e.target.checked ? row.feeQuoteIdx : undefined)}/>
          {t('lateTokenFundingConsent', { cap: row.fundingCapUsd })}</label>}
        <Button color="primary" disabled={busy || expired || !ready} onClick={() => void submit(true)}>
          {fundingRequired ? t('lateTokenAuthorize', { fee: row.feeCapUsd, funding: row.fundingCapUsd }) : t('lateSolAuthorize', { cap: row.feeCapUsd })}
        </Button>
      </>}
    </>}
  </section>;
}
