import { useCallback, useEffect, useRef, useState } from 'react';
import { Button } from 'antd-mobile';
import { useTranslation } from '@dexwallet/i18n';
import type { BeneficiaryPaymentsData } from '@dexwallet/api-contract/platform';
import { Failure } from '../../auth/context';
import { getBeneficiaryPayments } from '../../app/native/chain-transfer/beneficiary-payments';
import { paymentAsset, type BeneficiaryNetwork } from '../../api/deposit-assets';
import { LastSolDeposit, SolDepositLookup } from './sol-deposit';
import { LastBaseDeposit, BaseDepositOrder } from './base-deposit';
import { LastTronDeposit, TronDepositOrder } from './tron-deposit';
import { LastTonDeposit, TonDepositOrder } from './ton-deposit';

const historyViews = {
  ton: { Last: LastTonDeposit, Order: TonDepositOrder, empty: 'tonBeneficiaryEmpty' },
  solana: { Last: LastSolDeposit, Order: SolDepositLookup, empty: 'beneficiaryEmpty' },
  base: { Last: LastBaseDeposit, Order: BaseDepositOrder, empty: 'baseBeneficiaryEmpty' },
  tron: { Last: LastTronDeposit, Order: TronDepositOrder, empty: 'tronBeneficiaryEmpty' },
} as const;

export function BeneficiaryPaymentHistory({ userIdx }: { userIdx: string }) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false), [network, setNetwork] = useState<BeneficiaryNetwork>('solana');
  return <><Button block aria-expanded={open} onClick={() => setOpen(!open)}>{t('beneficiaryPayments')}</Button>
    {open && <><label>{t('nativeNetwork')}<select value={network} onChange={e => setNetwork(e.target.value as BeneficiaryNetwork)}>
      <option value="solana">{t('chainNetwork_solana-devnet')}</option><option value="base">{t('chainNetwork_base-sepolia')}</option><option value="tron">{t('chainNetwork_tron-nile')}</option>
      <option value="ton">{t('chainNetwork_ton-testnet')}</option>
    </select></label>
      <PaymentPage key={userIdx + ':' + network} userIdx={userIdx} network={network}/></>}</>;
}

function PaymentPage({ userIdx, network }: { userIdx: string; network: BeneficiaryNetwork }) {
  const { t } = useTranslation();
  const { Last, Order, empty } = historyViews[network];
  const [items, setItems] = useState<BeneficiaryPaymentsData['items']>(), [next, setNext] = useState('');
  const [busy, setBusy] = useState(false), [error, setError] = useState<unknown>();
  const active = useRef<AbortController>();
  const load = useCallback(async (before = '') => {
    active.current?.abort();
    const request = new AbortController(); active.current = request;
    setBusy(true); setError(undefined);
    try {
      const data = await getBeneficiaryPayments(network, before, request.signal);
      if (!request.signal.aborted) {
        setItems(prev => before ? [...(prev ?? []), ...data.items] : data.items);
        setNext(data.nextCursor ?? '');
      }
    } catch (e) { if (!request.signal.aborted) setError(e); }
    finally { if (!request.signal.aborted) setBusy(false); }
  }, [network]);
  useEffect(() => { void load(); return () => active.current?.abort(); }, [load]);
  return <>
    {busy && <p role="status">{t('common:loading')}</p>}
    {error !== undefined && <><Failure error={error}/><Button onClick={() => void load(items?.length ? next : '')}>{t('common:retry')}</Button></>}
    {items?.length === 0 && <p role="status">{t(empty)}</p>}
    {items && <Last userIdx={userIdx} payments={items}/>}
    {items?.map(p => {
      const asset = paymentAsset(network, p.assetId);
      return <article key={p.quoteIdx}><p>{t('recipientIdx')} · {p.beneficiaryIdx}</p>
        <p>{p.payQuantity} {asset?.symbol}{asset?.contract && ` · ${t('chainFixture')}`} · {t(p.grossUsd ? 'beneficiaryGross' : 'depositTarget')} ${p.grossUsd ?? p.targetUsd} · {new Date(p.acceptedAt).toLocaleString()}</p>
        {asset?.contract && <p className="chain-address">{t(network === 'tron' ? 'tronTokenContract' : network === 'ton' ? 'tonJettonMaster' : 'solTokenMint')} · {asset.contract}</p>}
        <Order idx={p.quoteIdx} payment={p}/></article>;
    })}
    {next && <Button disabled={busy} onClick={() => void load(next)}>{t('loadMoreRecords')}</Button>}</>;
}
