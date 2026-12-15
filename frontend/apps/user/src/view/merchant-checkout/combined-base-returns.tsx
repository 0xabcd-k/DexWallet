import { useEffect, useRef, useState } from 'react';
import { Button } from 'antd-mobile';
import { decodeData } from '@dexwallet/api-client';
import type { CombinedBaseReturnData, CombinedBaseReturnsData } from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { userRequest } from '../../api/account';
import { cents } from '../../api/transfers';
import { atomicAmount } from '../../app/native/chain-transfer/api';
import { baseDepositETH, baseDepositUSDC } from '../../app/native/chain-transfer/base-deposit-asset';
import { Failure } from '../../auth/context';

const prefix = '/v1/user/merchant-checkout/';
const cumulativeFeeRule = 'cumulative_v1';
const positiveAtoms = /^[1-9]\d{0,77}$/;

function units(atoms: string, decimals: number) {
  const digits = atoms.padStart(decimals + 1, '0');
  return digits.slice(0, -decimals) + '.' + digits.slice(-decimals).replace(/0+$/, '').padEnd(1, '0');
}

function principal(r: CombinedBaseReturnData) {
  const token = r.assetId === baseDepositUSDC;
  const atoms = token ? r.usdcAtoms : r.amountWei;
  if ((!token && r.assetId !== baseDepositETH) || (token ? r.amountWei : r.usdcAtoms) !== undefined ||
      typeof atoms !== 'string' || !positiveAtoms.test(atoms) || BigInt(atoms) >= (1n << 256n)) {
    throw new Error('Invalid Base refund asset or amount');
  }
  return { asset: token ? 'USDC' : 'ETH', amount: units(atoms, token ? 6 : 18) };
}

function checkReceipt(r: CombinedBaseReturnData) {
  principal(r);
  if (!/^0x[a-f0-9]{64}$/.test(r.incomingHash) || !/^0x[a-f0-9]{40}$/.test(r.refundAddress) ||
      !Array.isArray(r.attempts)) throw new Error('Invalid independent Base receipt');
  if (!r.feeQuoteIdx) return;
  const rate = atomicAmount(r.usdPerEth ?? '', 18);
  if (r.responsibility !== 'payer' || !rate || !/^[0-9a-f]{32}$/.test(r.feeQuoteIdx) || !r.expiresAt ||
      !r.feeCapWei || !positiveAtoms.test(r.feeCapWei) || !r.feeCapUsd ||
      !/^(0|[1-9]\d{0,77})$/.test(r.usedWei) || BigInt(r.usedWei) > BigInt(r.feeCapWei) ||
      BigInt(r.feeCapWei) * rate / (10n ** 34n) !== cents(r.feeCapUsd)) throw new Error('Inconsistent ETH refund fee');
}

export default function CombinedBaseReturns({ shareToken, refresh }: { shareToken: string; refresh: number }) {
  const [rows, setRows] = useState<CombinedBaseReturnData[]>([]);
  const [error, setError] = useState<unknown>();
  useEffect(() => {
    const controller = new AbortController();
    setRows([]); setError(undefined);
    void userRequest(prefix + 'combined-base-returns', decodeData<CombinedBaseReturnsData>, {
      method: 'POST', body: { shareToken }, signal: controller.signal,
    }).then(data => {
      data.items.forEach(checkReceipt);
      if (!controller.signal.aborted) setRows(data.items);
    }).catch(e => { if (!controller.signal.aborted) setError(e); });
    return () => controller.abort();
  }, [shareToken, refresh]);
  if (error !== undefined) return <Failure error={error}/>;
  return <>{rows.map(r => <Refund key={r.incomingHash} shareToken={shareToken} row={r}
    update={next => setRows(items => items.map(old => old.incomingHash === next.incomingHash ? next : old))}/>)}</>;
}

type Props = { row: CombinedBaseReturnData; shareToken: string; update: (value: CombinedBaseReturnData) => void };
function Refund({ row, shareToken, update }: Props) {
  const { t } = useTranslation();
  const active = useRef<AbortController>();
  const [busy, setBusy] = useState(false), [error, setError] = useState<unknown>();
  const [pending, setPending] = useState(false);
  const [expired, setExpired] = useState(false);
  const needs = row.state === 'needs_consent' && row.responsibility === 'payer';
  const ready = !!row.feeQuoteIdx && !expired && (row.expiresAt ?? 0) > Date.now();
  useEffect(() => () => active.current?.abort(), []);
  useEffect(() => {
    setExpired(false);
    if (!needs || !row.expiresAt) return;
    const id = setTimeout(() => setExpired(true), Math.max(0, row.expiresAt - Date.now()));
    return () => clearTimeout(id);
  }, [needs, row.expiresAt]);

  async function submit(authorize: boolean) {
    if (active.current || pending || !needs || (authorize && (!ready || (row.expiresAt ?? 0) <= Date.now()))) return;
    const controller = new AbortController();
    active.current = controller;
    setBusy(true); setError(undefined);
    try {
      const data = await userRequest(prefix + (authorize ? 'authorize' : 'quote') + '-combined-base-return',
        decodeData<CombinedBaseReturnsData>, { method: 'POST', signal: controller.signal, body: {
          shareToken, incomingHash: row.incomingHash,
          ...(authorize && { feeRule: cumulativeFeeRule, feeQuoteIdx: row.feeQuoteIdx, feeCapUsd: row.feeCapUsd }),
        } });
      if (controller.signal.aborted) return;
      const next = data.items.find(v => v.incomingHash === row.incomingHash);
      if (!next || next.assetId !== row.assetId || next.usdcAtoms !== row.usdcAtoms ||
          next.amountWei !== row.amountWei || next.refundAddress !== row.refundAddress ||
          next.responsibility !== 'payer' || !next.feeQuoteIdx || (authorize && (next.feeQuoteIdx !== row.feeQuoteIdx ||
          next.feeCapWei !== row.feeCapWei || next.feeCapUsd !== row.feeCapUsd || next.usdPerEth !== row.usdPerEth ||
          next.state === 'needs_consent'))) throw new Error('Unexpected Base refund receipt');
      checkReceipt(next);
      update(next);
    } catch (e) {
      if (!controller.signal.aborted) { setError(e); setPending(authorize); }
    } finally {
      active.current = undefined;
      if (!controller.signal.aborted) setBusy(false);
    }
  }

  const { asset, amount } = principal(row);
  return <section>
    <h3>{t('lateBaseTitle', { asset })} · {amount} {asset}</h3>
    <p role="status">{t('lateSol_' + row.state)}</p>
    <p className="chain-address">{t('lateSolIncoming')} · {row.incomingHash}</p>
    <p className="chain-address">{t('lateSolAddress')} · {row.refundAddress}</p>
    {row.responsibility && <p>{t('lateSolFee_' + row.responsibility)}</p>}
    {row.feeCapWei && <>
      <p>1 ETH = {row.usdPerEth} USD · {t('lateSolCap')} {units(row.feeCapWei, 18)} ETH / {row.feeCapUsd} USD</p>
      {needs && <p>{t('lateSolCumulative', { cap: row.feeCapUsd })}</p>}
      {!row.chargedUsd && <p>{t('lateSolRemainingFee')} · {units(String(BigInt(row.feeCapWei) - BigInt(row.usedWei)), 18)} ETH</p>}
    </>}
    {row.attempts.map(a => <p key={a.hash} className="chain-address">{t('lateSolOutgoing')} · {a.hash}
      {a.feeWei && <> · {a.feeWei} wei</>}
      {a.state === 'failed' && <> · {t('lateSolPrior_failed')}{a.decision && <> · {t(a.decision === 'platform_fault' ||
        row.responsibility === 'platform' ? 'lateSolPriorFee_platform' : 'lateSolPriorFee_payer')}</>}</>}
    </p>)}
    {row.chargedUsd && <p>{t('lateSolCharged')} · {row.chargedUsd} USD</p>}
    {error !== undefined && <Failure error={error}/>}
    {pending ? <p role="status">{t('orderCheckResult')}</p> : needs &&
      <Button disabled={busy} loading={busy} color="primary" onClick={() => void submit(ready)}>
        {ready ? t('lateSolAuthorize', { cap: row.feeCapUsd }) : t('lateSolQuote')}
      </Button>}
  </section>;
}
