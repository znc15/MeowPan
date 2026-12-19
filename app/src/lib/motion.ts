/* Material motion helpers shared by shell and controls. */

export function prefersReducedMotion(): boolean {
  if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return false;
  return window.matchMedia('(prefers-reduced-motion: reduce)').matches;
}

export function animateLocale() {
  const timing = { duration: 220, easing: 'ease-out' };
  for (const icon of document.querySelectorAll('[data-set-locale] svg')) {
    icon.animate(
      [
        { transform: 'rotate(-18deg) scale(0.8)', opacity: 0.5 },
        { transform: 'rotate(0) scale(1)', opacity: 1 },
      ],
      timing,
    );
  }
  const content = document.querySelectorAll(
    '#home-page-overlay main, #offline-shell main, #sidebar nav, #main-content, #breadcrumb-bar, #policy-current-label',
  );
  for (const section of content) {
    section.animate([{ opacity: 0.65 }, { opacity: 1 }], timing);
  }
}

/**
 * Installs the prototype Material ripple on every `.md-ripple` host.
 * Returns a cleanup function so React effects can unmount it cleanly.
 */
export function installMaterialRipple(): () => void {
  if (typeof document === 'undefined') return () => undefined;

  const onPointerDown = (event: PointerEvent) => {
    if (event.button !== 0) return;
    if (prefersReducedMotion()) return;
    const target = event.target;
    if (!(target instanceof Element)) return;
    if (target.closest('input, textarea, select')) return;
    const host = target.closest<HTMLElement>('.md-ripple');
    if (!host) return;
    const rect = host.getBoundingClientRect();
    if (rect.width <= 0 || rect.height <= 0) return;

    const size = Math.max(rect.width, rect.height);
    const wave = document.createElement('span');
    wave.className = 'md-ripple-wave';
    wave.setAttribute('aria-hidden', 'true');
    wave.style.width = `${size}px`;
    wave.style.height = `${size}px`;
    wave.style.left = `${event.clientX - rect.left - size / 2}px`;
    wave.style.top = `${event.clientY - rect.top - size / 2}px`;
    host.appendChild(wave);
    window.setTimeout(() => wave.remove(), 550);
  };

  document.addEventListener('pointerdown', onPointerDown);
  return () => document.removeEventListener('pointerdown', onPointerDown);
}
