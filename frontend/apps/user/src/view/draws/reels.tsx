import { useTranslation } from '@dexwallet/i18n';
import cherries from './icons/cherries.svg';
import apple from './icons/apple.svg';
import grapes from './icons/grapes.svg';
import lemon from './icons/lemon.svg';
import watermelon from './icons/watermelon.svg';
import orange from './icons/orange.svg';
import star from './icons/star.svg';
import smallCherries from './icons/cherries-small.svg';
import smallApple from './icons/apple-small.svg';
import smallLemon from './icons/lemon-small.svg';
import smallGrapes from './icons/grapes-small.svg';
import detailCherries from './icons/cherries-detail.svg';
import detailApple from './icons/apple-detail.svg';

const idle = [1, 2, 3];
const strip = [3, 6, 2, 7, 4, 1, 5];
const stops = [830, 1130, 1460] as const;
export const revealDuration = stops[2];

// One-based service symbols. Use the artwork exported at each size where available.
const artwork = {
  machine: [cherries, lemon, grapes, watermelon, orange, apple, star],
  mini: [smallCherries, smallLemon, smallGrapes, watermelon, orange, smallApple, star],
  detail: [detailCherries, smallLemon, smallGrapes, watermelon, orange, detailApple, star],
};

export function Reels({ values = idle, spinning = false, size = 'machine' }: {
  values?: number[] | undefined; spinning?: boolean; size?: keyof typeof artwork;
}) {
  const { t } = useTranslation();
  const label = spinning ? t('drawSpinning') : values.map(n => t(`drawFruit_${n}`)).join(' · ');
  const fruit = (value: number, key?: number) => <span key={key}><img alt="" src={artwork[size][value - 1]} /></span>;
  return <div className={`draw-reels draw-${size}`} role="img" aria-label={label}>
    {values.map((value, index) => <div key={index}>
      {spinning ? <div className="draw-strip" style={{ animationDuration: `${stops[index]}ms` }}>
        {fruit(value)}
        {strip.map((_, i) => fruit(strip[(i + index * 2) % strip.length]!, i))}
      </div> : fruit(value)}
    </div>)}
  </div>;
}
