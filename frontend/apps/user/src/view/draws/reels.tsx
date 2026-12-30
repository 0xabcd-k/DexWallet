import { useTranslation } from '@dexwallet/i18n';

const idle = [1, 2, 3];
const strip = [3, 6, 2, 7, 4, 1, 5];
const stops = [830, 1130, 1460] as const;
export const revealDuration = stops[2];

function Fruit({ value }: { value: number }) {
  return <i style={{ backgroundPositionX: `${(value - 1) * 100 / (strip.length - 1)}%` }} />;
}

export function Reels({ values = idle, spinning = false, compact = false }: {
  values?: number[] | undefined; spinning?: boolean; compact?: boolean;
}) {
  const { t } = useTranslation();
  const label = spinning ? t('drawSpinning') : values.map(n => t(`drawFruit_${n}`)).join(' · ');
  return <div className={compact ? 'draw-mini' : 'draw-reels'} role="img" aria-label={label}>
    {values.map((value, index) => <div key={index}>
      {spinning ? <div className="draw-strip" style={{ animationDuration: `${stops[index]}ms` }}>
        <Fruit value={value} />
        {strip.map((_, i) => <Fruit key={i} value={strip[(i + index * 2) % strip.length]!} />)}
      </div> : <Fruit value={value} />}
    </div>)}
  </div>;
}
