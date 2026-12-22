export function Facts({ rows }: { rows: [string, string | undefined][] }) {
  return <dl>{rows.map(([label, value]) => value && <div key={label}><dt>{label}</dt><dd>{value}</dd></div>)}</dl>;
}
