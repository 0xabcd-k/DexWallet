import { useEffect, useRef, useState } from 'react';
import { Button } from 'antd-mobile';
import { decodeData } from '@dexwallet/api-client';
import type { CombinedTonReturnData, CombinedTonReturnsData } from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { userRequest } from '../../api/account';
import { cents } from '../../api/transfers';
import { atomicAmount } from '../../app/native/chain-transfer/api';
import { Failure } from '../../auth/context';

const prefix = '/v1/user/merchant-checkout/';
const cumulativeFeeRule = 'cumulative_v1';
const jettonFeeRule = 'cumulative_jetton_v1';

function ton(nano: string) {
  const digits = nano.padStart(10, '0');
  return digits.slice(0, -9) + '.' + digits.slice(-9).replace(/0+$/, '').padEnd(1, '0');
}

function validate(r: CombinedTonReturnData) {
  const rate = atomicAmount(r.usdPerTon, 18);
  const validAmount = r.amountUsdt !== undefined
    ? r.amountNano === undefined && /^\d+\.\d{6}$/.test(r.amountUsdt) && !!atomicAmount(r.amountUsdt, 6) &&
      /^\d{1,19}$/.test(r.reserveCapNano ?? '') && /^\d{1,19}$/.test(r.feeCapNano) && BigInt(r.reserveCapNano!) < BigInt(r.feeCapNano)
    : r.reserveCapNano === undefined && /^[1-9]\d{0,18}$/.test(r.amountNano ?? '');
  if (!validAmount || !rate || !/^[0-9a-f]{64}$/.test(r.incomingHash) || !/^[0-9a-f]{32}$/.test(r.feeQuoteIdx) ||
      !/^0:[a-f0-9]{64}$/.test(r.refundAddress) ||
      !/^[1-9]\d{0,18}$/.test(r.feeCapNano) || !/^\d{1,19}$/.test(r.usedFailureNano) ||
      !Number.isSafeInteger(r.expiresAt) || typeof r.authorized !== 'boolean' ||
      BigInt(r.usedFailureNano) > BigInt(r.feeCapNano) ||
      !(r.responsibility === 'payer' || (r.responsibility === 'platform' && r.authorized)) ||
      cents(r.feeCapUsd) !== (r.responsibility === 'payer' ? BigInt(r.feeCapNano) * rate / 10n ** 25n : 0n)) {
    throw new Error('Invalid independent TON refund');
  }
}

export default function CombinedTonReturns({ shareToken, refresh }: { shareToken: string; refresh: number }) {
  const [rows, setRows] = useState<CombinedTonReturnData[]>([]);
  const [error, setError] = useState<unknown>();
  useEffect(() => {
    const controller = new AbortController();
    setError(undefined);
    void userRequest(prefix + 'combined-ton-returns', decodeData<CombinedTonReturnsData>, {
      method: 'POST', body: { shareToken }, signal: controller.signal,
    }).then(({ items }) => {
      items.forEach(validate);
      if (!controller.signal.aborted) setRows(items);
    }).catch(e => { if (!controller.signal.aborted) setError(e); });
    return () => controller.abort();
  }, [shareToken, refresh]);
  if (error !== undefined) return <Failure error={error}/>;
  return <>{rows.map(r => <Refund key={r.feeQuoteIdx} row={r} shareToken={shareToken}
    update={next => setRows(old => old.map(v => v.feeQuoteIdx === next.feeQuoteIdx ? next : v))}/>)}</>;
}

function Refund({ row, shareToken, update }: { row: CombinedTonReturnData; shareToken: string; update: (value: CombinedTonReturnData) => void }) {
  const { t } = useTranslation();
  const [busy, setBusy] = useState(false), [error, setError] = useState<unknown>();
  const active = useRef<AbortController>();
  const [expired, setExpired] = useState(row.expiresAt <= Date.now());
  useEffect(() => () => active.current?.abort(), []);
  useEffect(() => {
    if (row.authorized || expired) return;
    const timer = setTimeout(() => setExpired(true), Math.max(0, row.expiresAt - Date.now()));
    return () => clearTimeout(timer);
  }, [row, expired]);
  async function authorize() {
    if (active.current || row.authorized || row.responsibility !== 'payer' || row.expiresAt <= Date.now()) return;
    const controller = new AbortController();
    active.current = controller;
    setBusy(true);
    try {
      const { items } = await userRequest(prefix + 'authorize-combined-ton-return', decodeData<CombinedTonReturnsData>, {
        method: 'POST', signal: controller.signal, body: { shareToken, incomingHash: row.incomingHash,
          feeQuoteIdx: row.feeQuoteIdx, feeCapUsd: row.feeCapUsd, ...(row.amountUsdt ? { feeRule: jettonFeeRule, amountUsdt: row.amountUsdt, reserveCapNano: row.reserveCapNano }
            : { feeRule: cumulativeFeeRule }) },
      });
      const next = items.find(v => v.feeQuoteIdx === row.feeQuoteIdx);
      if (!next?.authorized || next.incomingHash !== row.incomingHash || next.refundAddress !== row.refundAddress ||
          next.amountNano !== row.amountNano || next.amountUsdt !== row.amountUsdt || next.reserveCapNano !== row.reserveCapNano ||
          next.feeCapUsd !== row.feeCapUsd || next.feeCapNano !== row.feeCapNano ||
          next.usdPerTon !== row.usdPerTon || next.responsibility !== row.responsibility) throw new Error('Unexpected refund authorization');
      validate(next);
      if (!controller.signal.aborted) update(next);
    } catch (e) { if (!controller.signal.aborted) setError(e); }
    finally { active.current = undefined; if (!controller.signal.aborted) setBusy(false); }
  }
  const state = row.receiveHash ? 'returned' : row.failureState === 'budget_exhausted' ? 'exhausted' :
    row.failureState === 'awaiting_review' ? 'refund_failed' : row.failureState === 'retry_ready' ? 'retry_pending' :
    row.authorized ? 'authorized' : 'needs_consent';
  return <section>
    <h3>{t('lateTokenTitle', { asset: row.amountUsdt ? t('merchantTestUsdt') : 'TON' })} · {row.amountUsdt ? row.amountUsdt + ' USDT' : ton(row.amountNano!) + ' TON'}</h3>
    <p role="status">{t('lateSol_' + state)}</p>
    <p className="chain-address">{t('lateSolIncoming')} · {row.incomingHash}</p>
    <p className="chain-address">{t('lateSolAddress')} · {row.refundAddress}</p>
    <p>{t('lateSolFee_' + row.responsibility)}</p>
    {row.responsibility === 'payer' && <>
      <p>1 TON = {row.usdPerTon} USD · {t('lateSolCap')} {ton(row.feeCapNano)} TON / {row.feeCapUsd} USD</p>
      {row.reserveCapNano && row.reserveCapNano !== '0' && <p>{t('lateTonUsdtReserve', { amount: ton(row.reserveCapNano) })}</p>}
      {!row.chargedUsd && <p>{t('lateSolRemainingFee')} · {ton(String(BigInt(row.feeCapNano) - BigInt(row.usedFailureNano)))} TON</p>}
    </>}
    {row.receiveHash && <p className="chain-address">{t('lateSolOutgoing')} · {row.receiveHash}</p>}
    {row.networkNano && <p>{t('lateTonNetwork')} · {ton(row.networkNano)} TON</p>}
    {row.fundingNano && row.fundingNano !== '0' && <p>{t('tonMerchantReturnFunding')} · {ton(row.fundingNano)} TON</p>}
    {row.chargedUsd && <p>{t('lateSolCharged')} · {row.chargedUsd} USD</p>}
    {error !== undefined ? <><Failure error={error}/><p>{t('orderCheckResult')}</p></> : !row.authorized &&
      (expired ? <p role="alert">{t('lateTonExpired')}</p> : <>
        <p>{t('lateSolCumulative', { cap: row.feeCapUsd })}</p>
        <Button disabled={busy} loading={busy} color="primary" onClick={() => void authorize()}>{t('lateSolAuthorize', { cap: row.feeCapUsd })}</Button>
      </>)}
  </section>;
}
