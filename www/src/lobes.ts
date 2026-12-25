/** The logo's lobe as an SVG path: a circle with one square corner, at the bottom right, around 0 0. */
export function lobe(size: number) {
  const r = size / 2;
  const c = r * .18;
  return `M${r} 0V${r - c}A${c} ${c} 0 0 1 ${r - c} ${r}H0A${r} ${r} 0 1 1 ${r} 0Z`;
}
