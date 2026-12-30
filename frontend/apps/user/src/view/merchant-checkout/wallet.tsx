import { useEffect, useState } from 'react';
import { useTranslation } from '@dexwallet/i18n';
import type { MerchantCheckoutData } from '@dexwallet/api-contract/platform';
import { WalletSelection, type PaymentWallet } from '../payment/wallet';

// Only these local accounts can produce the signatures required by checkout.
export function MerchantWallet({ wallets, selected, network, asset, row, disabled, choose }: {
  wallets: PaymentWallet[]; selected: string; network: string; asset: string;
  row: MerchantCheckoutData; disabled: boolean; choose: (id: string) => void;
}) {
  const { t } = useTranslation();
  const [editing, setEditing] = useState(false);
  const current = wallets.find(w => w.id === selected);
  return <>
    <button className="merchant-source" type="button" disabled={disabled || Date.now() >= row.expiresAt}
      onClick={() => setEditing(true)}>{t(current ? 'reviewChangeWallet' : 'chainChooseWallet')}</button>
    {current && <p className="chain-address">{current.name} · {t('chainLocal')}<br/><bdi>{current.address}</bdi></p>}
    {editing && <WalletSelection wallets={wallets} selected={selected} network={t('chainNetwork_' + network) + ' · ' + asset}
      cancel={() => setEditing(false)} useWallet={wallet => {
        setEditing(false);
        if (wallet.id !== selected && !disabled && Date.now() < row.expiresAt) choose(wallet.id);
      }}>
      <b>{row.amountUsd} USD</b><small>{row.merchantName} · {row.title}</small>
      <bdi>{t('returnOrderNumber')} · {row.idx}</bdi>
    </WalletSelection>}
  </>;
}

export function useCheckoutQuote<T extends { expiresAt: number }>(orderDeadline: number) {
  const { t } = useTranslation();
  const [stored, setQuote] = useState<T>();
  const [revision, tick] = useState(0);
  const deadline = stored && Math.min(orderDeadline, stored.expiresAt);
  const seconds = deadline ? Math.max(0, Math.ceil((deadline - Date.now()) / 1000)) : 0;
  useEffect(() => {
    if (!deadline || !seconds) return;
    const timer = setTimeout(() => tick(n => n + 1), Math.max(1, deadline - Date.now() - (seconds - 1) * 1000));
    return () => clearTimeout(timer);
  }, [deadline, seconds, revision]);
  const expired = !!stored && !seconds;
  const clock = stored && <p className="merchant-clock">
    {expired ? t('reviewExpiredQuote') : t('reviewCountdown', { seconds })}
  </p>;
  return { quote: expired ? undefined : stored, setQuote, clock, expired };
}
