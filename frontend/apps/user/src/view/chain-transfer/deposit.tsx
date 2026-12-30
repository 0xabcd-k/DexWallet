import './deposit.less';
import { AssetIcon } from '../chain-assets/picker';
import { ReviewAmount, ReviewPage } from '../payment/review';
import { usePaymentSources, WalletSelection } from '../payment/wallet';
import { useEffect, useReducer, useRef, useState } from 'react';
import { Button } from 'antd-mobile';
import { fromNano } from '@ton/ton';
import { useTranslation } from '@dexwallet/i18n';
import type { ChainAsset, ChainNetwork, DepositQuoteData } from '@dexwallet/api-contract/platform';
import { Failure } from '../../auth/context';
import { confirmDepositQuote, previewDeposit, validDepositTarget } from '../../app/native/chain-transfer/deposit';
import { addressFor } from '../../app/native/chain-assets/wallets';
import { useViewingWallets } from '../../app/native/chain-assets/use-wallets';
import { TonDepositOrder, LastTonDeposit } from './ton-deposit';
import { TronDepositOrder, LastTronDeposit } from './tron-deposit';
import { BaseDepositOrder, LastBaseDeposit } from './base-deposit';
import { BeneficiaryPaymentHistory } from './beneficiary-payments';
import { SolDepositAuthorization, LastSolDeposit } from './sol-deposit';
import { Link } from 'react-router';
import { isNativeTon, isTestUSDTJetton, testJettonAsset, tonJettonTransferNano } from '../../app/native/chain-transfer/ton-deposit-asset';
import { isNileDepositTRX, isNileDepositUSDT, nileDepositUSDT } from '../../api/tron-assets';
import { isBaseDepositETH, isBaseDepositUSDC } from '../../app/native/chain-transfer/base-deposit-asset';
import { isSolanaBeneficiaryAsset, solanaDepositSOL } from '../../api/solana-assets';
import { useChainCatalog } from './sources';

export default function AppDeposits({ userIdx, open, onClose }: { userIdx: string; open: boolean; onClose: () => void }) {
  const { t } = useTranslation();
  return <>
    <BeneficiaryPaymentHistory userIdx={userIdx}/>
    {open && <ReviewPage title={t('topUpTitle')} back={onClose}>
      <div className="topup-target">
        <span aria-hidden="true">$</span><bdi>{t('depositBeneficiary', { idx: userIdx })}</bdi>
      </div>
      <DepositFields key={userIdx} userIdx={userIdx} onClose={onClose}/>
      <div className="topup-history">
        <LastSolDeposit userIdx={userIdx}/>
        <LastTonDeposit userIdx={userIdx}/>
        <LastTronDeposit userIdx={userIdx}/>
        <LastBaseDeposit userIdx={userIdx}/>
      </div>
    </ReviewPage>}
  </>;
}

type DepositAsset = { network: ChainNetwork; asset: ChainAsset; native: ChainAsset; enabled: boolean };

function selectedDepositAsset(choices: DepositAsset[], id: string) {
  return choices.find(c => c.enabled && c.asset.id === id) ?? choices.find(c => c.enabled);
}

function DepositAssetField({ current, choices, onChange }: {
  current: DepositAsset; choices: DepositAsset[]; onChange: (id: string) => void;
}) {
  const { t } = useTranslation();
  const { asset, network } = current;
  return <label className="topup-asset">
    <AssetIcon symbol={asset.symbol}/>
    <span><small>{t('payAsset')}</small>
      <b>{asset.symbol}</b> · {t('chainNetwork_' + network.id)}
      {asset.origin === 'test_fixture' && <small>{t('chainFixture')}</small>}
    </span>
    <svg viewBox="0 0 24 24" aria-hidden="true"><path d="m9 5 7 7-7 7"/></svg>
    <select value={asset.id} aria-label={t('chainToken')} onChange={e => onChange(e.target.value)}>
      {choices.map(({ network: n, asset: a, enabled }) =>
        <option key={a.id} value={a.id} disabled={!enabled}>
          {t('chainNetwork_' + n.id)} · {a.symbol}{a.origin === 'test_fixture' && ` · ${t('chainFixture')}`}
        </option>)}
    </select>
  </label>;
}

export function BeneficiaryDeposit({ userIdx, beneficiaryIdx, beneficiaryName, target, selected, disabled, onSelect, onClose }: {
  userIdx: string; beneficiaryIdx: string; beneficiaryName?: string; target: string; selected: boolean; disabled: boolean; onSelect: () => void; onClose: () => void;
}) {
  const { t } = useTranslation(), catalog = useChainCatalog();
  const [assetID, setAssetID] = useState(solanaDepositSOL);
  if (catalog.loading) return <p role="status">{t('common:loading')}</p>;
  if (catalog.error !== undefined) return <><Failure error={catalog.error}/><Button onClick={catalog.retry}>{t('common:retry')}</Button></>;
  const choices = catalog.networks.flatMap(network => {
    if (!network.testnet) return [];
    // A known asset with the feature turned off may be shown as disabled.
    // A mismatched token identifier must never appear as a second copy.
    const option = (native: ChainAsset) => (asset: ChainAsset) => ({
      network, native, asset, enabled: network.enabled && asset.beneficiaryDeposit === true,
    });
    if (network.id === 'ton-testnet') {
      const native = network.assets.find(isNativeTon);
      if (!native) return [];
      return network.assets.filter(a => isNativeTon(a) || isTestUSDTJetton(a))
        .map(option(native));
    }
    if (network.id === 'tron-nile') {
      const trx = network.assets.find(isNileDepositTRX);
      if (!trx) return [];
      return network.assets.filter(a => isNileDepositTRX(a) || isNileDepositUSDT(a))
        .map(option(trx));
    }
    const solana = network.id === 'solana-devnet';
    if (!solana && network.id !== 'base-sepolia') return [];
    const native = network.assets.find(a => solana ? a.id === solanaDepositSOL && isSolanaBeneficiaryAsset(a) :
      isBaseDepositETH(a));
    if (!native) return [];
    return network.assets.filter(a => solana ? isSolanaBeneficiaryAsset(a) : isBaseDepositETH(a) || isBaseDepositUSDC(a))
      .map(option(native));
  });
  const choice = selectedDepositAsset(choices, assetID);
  if (!choice) return <p role="status">{t('beneficiaryUnavailable')}</p>;
  if (!selected) return <Button block disabled={disabled} onClick={onSelect}>{t('beneficiaryPayWallet')}</Button>;
  const { asset, network, native } = choice;
  return <>
    <DepositAssetField current={choice} choices={choices} onChange={setAssetID}/>
    <DepositSteps key={[asset.id, target, beneficiaryIdx].join(':')} network={network} asset={asset} native={native}
      target={target} userIdx={userIdx} beneficiaryIdx={beneficiaryIdx} beneficiaryName={beneficiaryName} onClose={onClose}/>
  </>;
}

function DepositFields({ userIdx, onClose }: { userIdx: string; onClose: () => void }) {
  const { t } = useTranslation(), catalog = useChainCatalog();
  const [assetID, setAssetID] = useState(''), [target, setTarget] = useState('');
  if (catalog.loading) return <p role="status">{t('common:loading')}</p>;
  if (catalog.error !== undefined) return <><Failure error={catalog.error}/><Button onClick={catalog.retry}>{t('common:retry')}</Button></>;
  const choices = catalog.networks.filter(n => n.testnet).flatMap(network => {
    const native = network.assets.find(a => a.origin === 'native');
    return native ? network.assets.map(asset => ({ network, asset, native, enabled: asset.depositPreview === true })) : [];
  });
  const selected = selectedDepositAsset(choices, assetID);
  if (!selected) return <><p>{t('depositNoPrices')}</p><Button onClick={catalog.retry}>{t('common:retry')}</Button></>;
  const invalid = !!target && !validDepositTarget(target);
  return <>
    <label className="topup-amount">
      <small>{t('topUpTarget')}</small>
      <input aria-label={t('depositTarget')} aria-invalid={invalid} value={target} placeholder="0.00" inputMode="decimal"
        maxLength={21} autoComplete="off" onChange={e => setTarget(e.target.value)}/>
      <b>USD</b>
    </label>
    {invalid && <small role="alert">{t('topUpInvalid')}</small>}
    <DepositAssetField current={selected} choices={choices} onChange={setAssetID}/>
    <DepositSteps key={selected.asset.id + ':' + target} userIdx={userIdx} network={selected.network}
      asset={selected.asset} native={selected.native} target={target} onClose={onClose}/>
  </>;
}

type EstimateInput = { asset: ChainAsset; native: ChainAsset; target: string; beneficiaryIdx?: string };
type DepositContext = EstimateInput & { userIdx: string; network: ChainNetwork; onClose: () => void; beneficiaryName?: string | undefined };
type Preliminary = Pick<DepositQuoteData, 'payQuantity'> & { deadline: number };

function DepositSteps({ userIdx, network, onClose, beneficiaryName, ...input }: DepositContext) {
  const { t } = useTranslation();
  const [initial, setInitial] = useState<Preliminary>();
  return <>
    <p className="topup-test">{t('depositTestNote')}</p>
    {!initial ? <DepositEstimate {...input} onChooseWallet={setInitial}/> :
      <DepositWallet {...input} userIdx={userIdx} network={network} initial={initial} beneficiaryName={beneficiaryName} cancel={() => setInitial(undefined)} onClose={onClose}/>}
  </>;
}

function DepositWallet({ userIdx, network, initial, cancel, onClose, beneficiaryName, ...input }: DepositContext & {
  initial: Preliminary; cancel: () => void;
}) {
  const { t } = useTranslation(), source = useViewingWallets(userIdx);
  const [editing, setEditing] = useState(true), [locked, setLocked] = useState(false);
  const ton = network.id === 'ton-testnet';
  const wallets = source.wallets.flatMap(w => {
    const address = addressFor(w, network);
    if (!address) return [];
    if (w.source === 'external' && (!ton || input.beneficiaryIdx)) return [];
    if (w.source === 'local' && ton && w.tonVersion !== 'v5r1') return [];
    return [{ id: w.id, name: w.name, source: w.source, address }];
  });
  const { sources, selected, setSelected, setTemporary } = usePaymentSources(wallets);
  const wallet = sources.find(w => w.id === selected);
  const networkName = t('chainNetwork_' + network.id);
  const amountLabel = t(input.beneficiaryIdx ? 'beneficiaryGross' : 'topUpTarget');
  const recipient = input.beneficiaryIdx
    ? [t('recipient'), beneficiaryName, input.beneficiaryIdx].filter(Boolean).join(' · ')
    : t('depositBeneficiary', { idx: userIdx });
  const seconds = useSecondsLeft(editing || !wallet ? initial.deadline : undefined);
  if (editing || !wallet) return <WalletSelection searchable network={networkName} wallets={sources} selected={selected}
    tonNetwork={ton && !input.beneficiaryIdx && import.meta.env.TON_MANIFEST_URL ? network.id : undefined}
    cancel={wallet ? () => setEditing(false) : cancel} useWallet={(next, connected) => {
      if (connected) setTemporary(connected);
      setSelected(next.id); setEditing(false);
    }}>
    <b>{amountLabel} · {input.target} USD</b>
    <bdi>{recipient}</bdi>
    <small>{seconds ? t('topUpIndicative', { amount: initial.payQuantity, symbol: input.asset.symbol }) : t('topUpReprice', { symbol: input.asset.symbol })}</small>
    {input.asset.origin === 'test_fixture' && <small>{t('chainFixture')}</small>}
    {ton && <small>{t('depositTONRelay')}</small>}
    {input.asset.id === 'base-sepolia:eth' && <small>{t('depositETHDelegation')}</small>}
    {source.loading && <p role="status">{t('common:loading')}</p>}
    {source.error !== undefined && <><Failure error={source.error}/><Button onClick={source.refresh}>{t('common:retry')}</Button></>}
    {!source.loading && !sources.length && <Link to="/local-wallets">{t('localWallets')}</Link>}
  </WalletSelection>;
  const local = wallet.source !== 'external';
  return <ReviewPage title={t('topUpReview')} back={locked ? onClose : cancel}>
    <ReviewAmount amount={input.target} unit="USD"><p>{amountLabel}</p></ReviewAmount>
    <div className="review-source">
      <small>{recipient}</small>
      <b>{input.asset.symbol} · {networkName}{input.asset.origin === 'test_fixture' && ` · ${t('chainFixture')}`}</b>
      {!locked && <button type="button" className="review-link" onClick={() => setEditing(true)}>{t('reviewChangeWallet')}</button>}
      <small>{t('chainFromAddress')}</small><b>{wallet.name}</b>
      <bdi>{wallet.address}</bdi>
    </div>
    <DepositEstimate key={wallet.address} {...input} walletAddress={wallet.address} autoEstimate onLock={() => setLocked(true)}
      {...(local ? { local: { userIdx, walletId: wallet.id } } : {})}/>
  </ReviewPage>;
}

function useSecondsLeft(deadline?: number) {
  const [, tick] = useReducer((n: number) => n + 1, 0);
  const remaining = deadline ? Math.max(0, deadline - Date.now()) : 0;
  useEffect(() => {
    if (!remaining) return;
    const timer = window.setTimeout(tick, Math.min(remaining, 1000));
    document.addEventListener('visibilitychange', tick);
    return () => { clearTimeout(timer); document.removeEventListener('visibilitychange', tick); };
  }, [remaining]);
  return Math.ceil(remaining / 1000);
}

export function DepositEstimate({ asset, native, target, beneficiaryIdx, walletAddress, local, onChooseWallet, onLock, autoEstimate, preview = previewDeposit }: EstimateInput & {
  walletAddress?: string; local?: { userIdx: string; walletId: string }; onChooseWallet?: (initial: Preliminary) => void;
  autoEstimate?: boolean; onLock?: () => void; preview?: typeof previewDeposit;
}) {
  const { t } = useTranslation();
  const [quote, setQuote] = useState<DepositQuoteData & { deadline: number }>(), [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  const [confirmedAt, setConfirmedAt] = useState<number>(), [attempted, setAttempted] = useState(false);
  const active = useRef<AbortController | null>(null);
  const seconds = useSecondsLeft(quote?.deadline);
  const expired = seconds <= 0;
  // The wallet review is keyed by asset, amount, beneficiary and source. Mounting it
  // can request a read-only fee estimate, never confirmation or a signature.
  useEffect(() => {
    if (autoEstimate) void estimate();
    return () => active.current?.abort();
  }, []);
  async function estimate() {
    if (attempted) return;
    active.current?.abort();
    const started = Date.now();
    const request = new AbortController(); active.current = request;
    setQuote(undefined); setError(undefined); setBusy(true);
    try {
      const next = await preview(asset, native, target, request.signal, walletAddress, beneficiaryIdx, !!local);
      if (!request.signal.aborted) {
        const deadline = started + (next.expiresAt - next.quotedAt);
        setQuote({ ...next, deadline });
      }
    } catch (e) { if (!request.signal.aborted) setError(e); }
    finally { if (!request.signal.aborted) setBusy(false); }
  }
  async function confirm() {
    if (!quote?.quoteIdx || busy || confirmedAt !== undefined) return;
    const { deadline, ...terms } = quote;
    if (!attempted && Date.now() >= deadline) return;
    onLock?.();
    const request = new AbortController(); active.current = request;
    setError(undefined); setBusy(true); setAttempted(true);
    try {
      const at = await confirmDepositQuote(terms, attempted, request.signal);
      if (!request.signal.aborted) setConfirmedAt(at);
    } catch (e) { if (!request.signal.aborted) setError(e); }
    finally { if (!request.signal.aborted) setBusy(false); }
  }
  const canConfirm = !!quote?.quoteIdx && !!local && !!(quote.solOrderIdx || quote.baseValidBefore || quote.tronRefBlock || quote.tonValidUntil);
  const choose = !expired && quote?.walletFeePreview && onChooseWallet;
  return <div className="topup-estimate">
    {asset.origin === 'test_fixture' && <small>{t(asset.id === nileDepositUSDT ? 'tronTokenContract' : asset.id === testJettonAsset ? 'tonJettonMaster' : 'solTokenMint')} · {asset.contract}</small>}
    {error !== undefined && <Failure error={error}/>}
    {confirmedAt !== undefined && expired && <small>{t('topUpSignExpired')}</small>}
    {quote && expired && !attempted && <p role="status">{t('depositExpired')}</p>}
    {quote && (!expired || attempted) && <>
      <DepositPricing quote={quote} native={native} asset={asset}/>
      {!attempted && <p className="topup-clock">{t('topUpCountdown', { seconds })}</p>}
      {!canConfirm && !choose && !quote.feeFundingPending && <p className="review-note">{t('topUpPreviewOnly')}</p>}
    </>}
    {choose && <button className="review-primary" onClick={() => {
      if (Date.now() < quote.deadline) choose(quote);
    }}>{t('chainChooseWallet')}</button>}
    {!attempted && <button className={quote && !expired ? 'review-link' : 'review-primary'} disabled={!validDepositTarget(target) || busy}
      onClick={() => void estimate()}>{t(busy ? 'common:loading' : walletAddress ? 'depositGetWalletFee' : 'depositGetEstimate')}</button>}
    {canConfirm && quote && (confirmedAt !== undefined
      ? <p role="status">{t('depositQuoteSaved', { idx: quote.quoteIdx })}</p>
      : (!expired || attempted) && <button className="review-primary" disabled={busy} onClick={() => void confirm()}>
        {t(busy ? 'common:loading' : attempted ? 'depositCheckConfirmation' : 'depositConfirmQuote')}</button>)}
    {quote?.tonValidUntil && quote.quoteIdx && confirmedAt !== undefined && local &&
      <TonDepositOrder key={quote.quoteIdx} idx={quote.quoteIdx} quote={quote} local={local} expired={expired}/>}
    {quote?.tronRefBlock && quote.quoteIdx && confirmedAt !== undefined && local &&
      <TronDepositOrder key={quote.quoteIdx} idx={quote.quoteIdx} quote={quote} local={local} expired={expired}/>}
    {quote?.baseValidBefore && quote.quoteIdx && confirmedAt !== undefined && local &&
      <BaseDepositOrder key={quote.quoteIdx} idx={quote.quoteIdx} quote={quote} local={local} expired={expired}/>}
    {quote?.solOrderIdx && confirmedAt !== undefined && local &&
      <SolDepositAuthorization key={quote.solOrderIdx} local={local} quote={quote} expired={expired}/>}
  </div>;
}

function DepositPricing({ quote, asset, native }: { quote: DepositQuoteData; asset: ChainAsset; native: ChainAsset }) {
  const { t, i18n } = useTranslation();
  return <>
    <dl className="review-facts">
      <dt>{t('depositRate')}</dt><dd>1 {asset.symbol} = ${quote.usdPerCoin}</dd>
      <dt>{t('depositRateSource')}</dt><dd>{t(quote.rateSource === 'kraken' ? 'depositSourceKraken' : 'depositSourceTest')} · {new Date(quote.asOf).toLocaleString(i18n.resolvedLanguage)}</dd>
      <dt>{t(quote.beneficiaryIdx || quote.tonSenderPaidGas !== undefined ? 'depositTransferQuantity' : 'depositPay')}</dt><dd>{quote.payQuantity} {asset.symbol}</dd>
      {quote.delegatedEnergy !== undefined && <><dt>{t('depositPlatformEnergy')}</dt><dd>{quote.delegatedEnergy}</dd></>}
      {quote.delegatedBandwidth !== undefined && <><dt>{t('depositPlatformBandwidth')}</dt><dd>{quote.delegatedBandwidth}</dd></>}
      <dt>{t(quote.delegatedBandwidth !== undefined ? 'depositTrxBurn' : quote.tonSimulatedGas ? 'tonBudgetWithStorage' : quote.feeBlockHash || quote.emulatedMessageHash ? 'depositPreSignGas' : quote.walletAddress ? 'depositNetworkGas' : 'depositGas')}</dt><dd>{quote.estimatedGas} {native.symbol} · ${quote.gasUsd}</dd>
      {quote.tonSimulatedGas && <><dt>{t('tonSimulatedFee')}</dt><dd>{quote.tonSimulatedGas} TON</dd></>}
      {quote.tonSenderPaidGas !== undefined && <><dt>{t('tonEstimatedSenderCost')}</dt><dd>{quote.tonSenderPaidGas} TON</dd></>}
      {quote.maxGas !== undefined && !quote.tonSimulatedGas && <><dt>{t('depositMaxGas')}</dt><dd>{quote.maxGas} {native.symbol}</dd></>}
      {quote.relayAttached && <><dt>{t('depositRelayAttached')}</dt><dd>{quote.relayAttached} {native.symbol}</dd>
        {isTestUSDTJetton(asset) && <><dt>{t('depositRelayJettonForward')}</dt><dd>{fromNano(tonJettonTransferNano)} {native.symbol}</dd></>}
        <dt>{t(quote.tonFailureFeeCapUsd !== undefined ? 'depositSizedRelaySurplus' : 'depositRelaySurplus')}</dt><dd>{quote.relaySurplus} {native.symbol}</dd></>}
      {quote.jettonExcess && <><dt>{t('depositJettonExcess')}</dt><dd>{quote.jettonExcess} {native.symbol}</dd></>}
      {quote.accountFunding && <><dt>{t(quote.jettonExcess ? 'depositJettonReserve' : 'depositAccountFunding')}</dt><dd>{quote.accountFunding} {native.symbol} · ${quote.accountFundingUsd}</dd></>}
      <dt className="review-total">{t(quote.beneficiaryIdx ? 'beneficiaryNet' : 'depositNet')}</dt><dd className="review-total">${quote.netUsd}</dd>
    </dl>
    {quote.solFailureFeeCapUsd !== undefined && <p role="status">{t(quote.feeFundingPending ? 'solReserveInsufficient' : 'solReserveConsent', { cap: quote.solFailureFeeCapUsd })}</p>}
    {quote.baseFailureFeeCapUsd !== undefined && <><p>1 ETH = {quote.baseGasUsdPerEth} USD</p><p role="status">{t(quote.feeFundingPending ? 'solReserveInsufficient' : 'solReserveConsent', { cap: quote.baseFailureFeeCapUsd })}</p></>}
    {quote.tonFailureFeeCapUsd !== undefined && <><p>1 TON = {quote.tonGasUsdPerTon} USD</p><p role="status">{t(quote.feeFundingPending ? 'tonDepositFailureFeePreview' : 'solReserveConsent', { cap: quote.tonFailureFeeCapUsd })}</p></>}
    {quote.feeFundingPending && quote.tonFailureFeeCapUsd === undefined && quote.baseFailureFeeCapUsd === undefined && quote.solFailureFeeCapUsd === undefined && <p role="status">{t(isNileDepositTRX(native) ? 'nileDepositFeePreview' : 'sponsoredFeePreview')}</p>}
  </>;
}
