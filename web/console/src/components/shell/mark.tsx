export function Mark({ className }: { className?: string }) {
  return (
    <svg viewBox="0 0 64 64" aria-hidden="true" className={className}>
      <rect width="64" height="64" rx="14" className="fill-mark-tile" />
      <rect x="4.5" y="26" width="7" height="12" rx="2.5" fill="#c46a4a" />
      <rect x="52.5" y="26" width="7" height="12" rx="2.5" fill="#c46a4a" />
      <rect x="9.5" y="12.5" width="45" height="39" rx="11.5" className="fill-mark-head" />
      <rect x="15.5" y="21.5" width="33" height="20" rx="8" className="fill-mark-tile" />
      <polyline points="23.5,31.5 29.5,37 40.5,26" fill="none" stroke="#7fb4e3" strokeWidth="4.8" strokeLinecap="round" strokeLinejoin="round" />
    </svg>
  );
}
