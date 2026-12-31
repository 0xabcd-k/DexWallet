import { useState } from 'react';
import { useTranslation } from '@dexwallet/i18n';
import type { MerchantCheckoutData } from '@dexwallet/api-contract/platform';
import { useSecondsLeft } from '../payment/use-seconds-left';
import { useContribution } from './split';
import { WalletSelection, type PaymentWallet } from '../payment/wallet';

// Only these local accounts can produce the signatures required by checkout.
export function MerchantWallet({ wallets, selected, network, asset, row, disabled, choose }: {
  wallets: PaymentWallet[]; selected: string; network: string; asset: string;
  row: MerchantCheckoutData; disabled: boolean; choose: (id: string) => void;
}) {
  const { t } = useTranslation();
  const [editing, setEditing] = useState(false);
  const split = useContribution();
  const current = wallets.find(w => w.id === selected);
  return <>
    <button className="merchant-source" type="button" disabled={disabled || split === null || Date.now() >= row.expiresAt}
      onClick={() => setEditing(true)}>{t(current ? 'reviewChangeWallet' : 'chainChooseWallet')}</button>
    {current && <p className="chain-address">{current.name} · {t('chainLocal')}<br/><bdi>{current.address}</bdi></p>}
    {editing && <WalletSelection wallets={wallets} selected={selected} network={t('chainNetwork_' + network) + ' · ' + asset}
      cancel={() => setEditing(false)} useWallet={wallet => {
        setEditing(false);
        if (wallet.id !== selected && !disabled && Date.now() < row.expiresAt) choose(wallet.id);
      }}>
      <b>{split?.remainder ?? row.amountUsd} USD</b>
      {split && <small>{t('checkoutWalletPart', { balance: split.balance, total: row.amountUsd })}</small>}
      <small>{row.merchantName} · {row.title}</small>
      <bdi>{t('returnOrderNumber')} · {row.idx}</bdi>
    </WalletSelection>}
  </>;
}

export function useCheckoutQuote<T extends { expiresAt: number }>(orderDeadline: number) {
  const { t } = useTranslation();
  const split = useContribution();
  const [offer, setOffer] = useState<{ data: T; split: typeof split }>();
  const stored = offer?.split === split ? offer?.data : undefined;
  const setQuote = (data: T | undefined) => setOffer(data ? { data, split } : undefined);
  const seconds = useSecondsLeft(stored && Math.min(orderDeadline, stored.expiresAt));
  const expired = !!stored && !seconds;
  const clock = stored && <p className="merchant-clock">
    {expired ? t('reviewExpiredQuote') : t('reviewCountdown', { seconds })}
  </p>;
  return { quote: expired ? undefined : stored, setQuote, clock, expired };
}
