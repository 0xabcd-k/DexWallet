import { useLayoutEffect, useRef } from 'react';
import { useTranslation } from '@dexwallet/i18n';

function Friends() {
  return <>
    <path d="m211 86 74-51 24 66Z" fill="none" stroke="#9af5cf" strokeWidth="1.5" strokeDasharray="4 3"/>
    {([[285, 35, 17], [309, 101, 14], [226, 78, 26]] as const).map(([x, y, r]) =>
      <g key={x} transform={`translate(${x} ${y}) scale(${r / 20})`}>
        <circle r="20" fill="url(#mint-friends)" stroke="#b4ffda"/>
        <circle cy="-5" r="6" fill="#0c5744"/>
        <path d="M-11 10C-11-1 11-1 11 10Q0 18-11 10" fill="#0c5744"/>
      </g>)}
    <g transform="translate(271 87) rotate(16)">
      <circle r="24" cy="3" fill="#9a6b32"/><circle r="24" fill="url(#gold-friends)" stroke="#fff0bc"/>
      <circle r="19" stroke="#ae7a37" fill="none"/>
      <path d="M0-14Q2-2 13 0 2 2 0 14-2 2-13 0-2-2 0-14" fill="#866131"/>
    </g>
  </>;
}

function Cards() {
  return <>
    <rect x="205" y="32" width="66" height="91" rx="9" transform="rotate(-18 238 77)" fill="url(#mint-poker)" stroke="#bdfae0"/>
    <path d="m211 45 9 8-5 11-9-7Z" fill="#0b503c"/>
    <g transform="rotate(14 272 69)">
      <rect x="235" y="20" width="73" height="99" rx="9" fill="url(#gold-poker)" stroke="#fff0bc"/>
      <rect x="240" y="25" width="63" height="89" rx="6" fill="#17242a"/>
      <path d="M271 44C265 54 250 60 250 72a11 11 0 0 0 19 7l-6 14h16l-6-14a11 11 0 0 0 19-7c0-12-15-18-21-28" fill="url(#gold-poker)"/>
      <path d="m245 42 4-10 4 10m-6-4h4" fill="none" stroke="#ffdf99" strokeWidth="2"/>
    </g>
  </>;
}

function Wallet() {
  return <g transform="translate(225 36) rotate(-10 48 40)" strokeLinejoin="round">
    <rect y="9" width="86" height="73" rx="12" fill="#167656" stroke="#59e6aa"/>
    <rect x="10" y="3" width="69" height="45" rx="7" fill="url(#gold-pay)" transform="rotate(-9 45 24)"/>
    <path d="M0 18Q3 24 13 24h72q9 0 9 9v43q0 10-10 10H12Q0 86 0 74Z" fill="url(#mint-pay)" stroke="#c1ffe4"/>
    <path d="M26 40 40 54 26 68 12 54Z" fill="#0d654a"/>
    <rect x="62" y="41" width="38" height="27" rx="12" fill="#0a4434" stroke="#9affd3"/>
    <circle cx="76" cy="54.5" r="5" fill="url(#gold-pay)"/>
  </g>;
}

function Store() {
  return <g transform="translate(228 32)">
    <rect x="5" y="20" width="88" height="64" rx="6" fill="url(#gold-store)"/>
    <path fill="#13312d" d="M14 44h41v29H14zm48 0h22v40H62z"/>
    <path fill="#278369" d="m14 70 30-26H14z"/>
    <path d="M74 60v6" stroke="#ffdd91" strokeWidth="3" strokeLinecap="round"/>
    {[0, 1, 2, 3, 4].map(i => <path key={i}
      d={`M${10 + 16 * i} 0h16L${20 * (i + 1)} 26a10 10 0 0 1-20 0Z`}
      fill={i % 2 ? 'url(#gold-store)' : 'url(#mint-store)'}/>)}
  </g>;
}

const posters = [
  { id: 'friends', title: 'posterInvite', accent: 'posterEarn', Art: Friends },
  { id: 'poker', title: 'posterPoker', accent: 'posterComing', Art: Cards },
  { id: 'pay', title: 'posterPay', accent: 'posterEasy', Art: Wallet },
  { id: 'store', title: 'posterMerchant', accent: 'posterBusiness', Art: Store },
];

export function Posters({ selected, select }: { selected: number; select: (index: number) => void }) {
  const { t } = useTranslation();
  const track = useRef<HTMLDivElement>(null);
  const initial = useRef(selected);
  useLayoutEffect(() => {
    const node = track.current;
    if (node) node.scrollLeft = node.clientWidth * initial.current;
  }, []);
  if (!posters.length) return null;
  return <section className="wallet-posters" aria-label={t('posters')}>
    <div className="poster-track" ref={track} onScroll={({ currentTarget }) => {
      const index = Math.round(currentTarget.scrollLeft / currentTarget.clientWidth);
      if (posters[index]) select(index);
    }}>
      {posters.map(({ id, title, accent, Art }, index) =>
        <div className={`poster poster-${id}`} key={id} aria-hidden={selected !== index}>
          <svg viewBox="0 0 342 168" aria-hidden="true">
            <defs>
              <linearGradient id={`mint-${id}`} x2=".65" y2="1">
                <stop stopColor="#d7ffef"/><stop offset=".48" stopColor="#60f9b2"/><stop offset="1" stopColor="#15936e"/>
              </linearGradient>
              <linearGradient id={`gold-${id}`} x2=".8" y2="1">
                <stop stopColor="#fff5d3"/><stop offset=".5" stopColor="#f7d18a"/><stop offset="1" stopColor="#bd8946"/>
              </linearGradient>
            </defs>
            <g fill="none" stroke="currentColor" opacity=".18" transform="rotate(-22 271 70)">
              <ellipse cx="271" cy="70" rx="145" ry="48"/><ellipse cx="271" cy="70" rx="125" ry="64"/>
              <circle cx="271" cy="70" r="92" strokeDasharray="2 5"/>
            </g>
            <Art />
            <path d="m210 24 2 8 8 2-8 2-2 8-2-8-8-2 8-2Zm87 94 2 6 6 2-6 2-2 6-2-6-6-2 6-2Z" fill="#ffe4a3"/>
          </svg>
          <p>{t(title)}<strong>{t(accent)}</strong></p>
        </div>)}
    </div>
    <div className="poster-pages">
      {posters.map(({ id }, index) => <button type="button" key={id} aria-label={t('posterSelect', { number: index + 1 })}
        aria-current={selected === index} onClick={() => {
          const node = track.current;
          if (node) node.scrollTo({ left: node.clientWidth * index });
        }} />)}
    </div>
  </section>;
}
