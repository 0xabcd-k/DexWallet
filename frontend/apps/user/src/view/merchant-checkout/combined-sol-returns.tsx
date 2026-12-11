import { useEffect, useRef, useState } from 'react';
import { Button } from 'antd-mobile';
import { decodeData } from '@dexwallet/api-client';
import type { CombinedSolReturnData, CombinedSolReturnsData } from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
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
    if (authorize && (!knownRule || row.state !== 'needs_consent' || !row.feeQuoteIdx || row.feeCapUsd === undefined || (row.expiresAt ?? 0) <= Date.now())) return;
    running.current = true; setBusy(true); setError(undefined);
    try {
      const next = await userRequest(checkout + (authorize ? 'authorize-combined-sol-return' : 'quote-combined-sol-return'), decodeData<CombinedSolReturnData>, {
        method: 'POST', body: { shareToken, signature: row.signature, instruction: row.instruction,
          ...(authorize && { feeQuoteIdx: row.feeQuoteIdx, feeCapUsd: row.feeCapUsd, ...(row.feeRule && { feeRule: row.feeRule }) }) },
      });
      if (next.signature !== row.signature || next.instruction !== row.instruction || next.refundAddress !== row.refundAddress ||
        next.amountSol !== row.amountSol || next.responsibility !== 'payer' || !next.feeQuoteIdx || next.feeCapUsd === undefined ||
        (authorize && (next.feeQuoteIdx !== row.feeQuoteIdx || next.feeCapUsd !== row.feeCapUsd || (next.feeRule ?? successOnlyFeeRule) !== (row.feeRule ?? successOnlyFeeRule) || !['authorized','signed','returned'].includes(next.state)))) {
        throw new Error('Unexpected SOL return receipt');
      }
      update(next);
    } catch (e) { setError(e); }
    finally { running.current = false; setBusy(false); }
  }
  return <section>
    <h3>{t('lateSolTitle')} · {row.amountSol} SOL</h3>
    <p role="status">{t('lateSol_' + row.state)}</p>
    <p className="chain-address">{t('lateSolIncoming')} · {row.signature} #{row.instruction}</p>
    {row.refundAddress && <p className="chain-address">{t('lateSolAddress')} · {row.refundAddress}</p>}
    {row.responsibility && <p>{t('lateSolFee_' + row.responsibility)}</p>}
    {row.usdPerSol && <p>1 SOL = {row.usdPerSol} USD · {t('lateSolCap')} {row.feeCapUsd} USD</p>}
    {row.feeSol && <p>{t('transferFee')} · {row.feeSol} SOL</p>}
    {payer && row.feeRule === cumulativeFeeRule && <p>{t('lateSolCumulative', { cap: row.feeCapUsd })}</p>}
    {row.priorPayerFeeSol && <p>{t('lateSolPriorTotal')} · {row.priorPayerFeeSol} SOL</p>}
    {row.remainingFeeSol && <p>{t('lateSolRemainingFee')} · {row.remainingFeeSol} SOL</p>}
    {row.chargedUsd !== undefined && <p>{t('lateSolCharged')} · {row.chargedUsd} USD</p>}
    {row.priorAttempts?.map(a => <p key={a.signature} className="chain-address">{t('lateSolPrior_' + a.outcome)} · {a.signature}<br/>
      {t('transferFee')} · {a.networkFeeSol} SOL {a.feeBearer !== 'none' && t('lateSolPriorFee_' + a.feeBearer)}</p>)}
    {row.returnSignature && <p className="chain-address">{t('lateSolOutgoing')} · {row.returnSignature}</p>}
    {error !== undefined && <Failure error={error}/>}
    {payer && ['needs_consent', 'authorized'].includes(row.state) && <>
      <Button disabled={busy} onClick={() => void submit(false)}>{t('lateSolQuote')}</Button>
      {row.state === 'needs_consent' && row.feeQuoteIdx && row.feeCapUsd !== undefined &&
        <Button color="primary" disabled={busy || expired || !knownRule} onClick={() => void submit(true)}>{t('lateSolAuthorize', { cap: row.feeCapUsd })}</Button>}
    </>}
  </section>;
}
