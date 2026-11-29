// M23 (item 5): motion helpers obeying prefers-reduced-motion.

export function prefersReducedMotion(): boolean {
  return typeof window !== 'undefined' && window.matchMedia('(prefers-reduced-motion: reduce)').matches;
}

/**
 * Tweens a numeric value smoothly over durationMs (120-250 ms) using ease-out.
 * Calls onUpdate immediately with `to` when reduced-motion is active.
 */
export function animateNumber(
  from: number,
  to: number,
  durationMs: number,
  onUpdate: (value: number) => void,
): () => void {
  if (from === to || prefersReducedMotion() || typeof requestAnimationFrame === 'undefined') {
    onUpdate(to);
    return () => {};
  }
  const dur = Math.min(250, Math.max(120, durationMs));
  const start = performance.now();
  let raf = 0;
  const tick = (now: number) => {
    const t = Math.min(1, (now - start) / dur);
    const eased = 1 - (1 - t) * (1 - t);
    onUpdate(Math.round(from + (to - from) * eased));
    if (t < 1) raf = requestAnimationFrame(tick);
  };
  raf = requestAnimationFrame(tick);
  return () => cancelAnimationFrame(raf);
}
