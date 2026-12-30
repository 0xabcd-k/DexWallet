// Show cents without converting arbitrary-precision strings to JS numbers.
export function displayUSD(value: string) {
  const [whole = '', fraction = ''] = value.split('.');
  if (whole === '0' && fraction.startsWith('00') && /[1-9]/.test(fraction)) return '< $0.01';
  return '≈ $' + whole.replace(/\B(?=(\d{3})+(?!\d))/g, ',') + '.' + fraction.padEnd(2, '0').slice(0, 2);
}
