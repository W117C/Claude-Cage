import rawSvg from "../public/logo.svg?raw";

// Inline the vector mark so the favicon and every first-screen render share one
// source without a second network request. The wrapper takes the caller's CSS
// box (className) and the svg fills it.
const inlineSvg = rawSvg.replace(/\s(width|height)="926"/g, "").replace("<svg ", '<svg width="100%" height="100%" ');

export function Logo({ className, alt = "Cage" }) {
  return <span className={className} style={{ display: "inline-block", lineHeight: 0 }} role="img" aria-label={alt} dangerouslySetInnerHTML={{ __html: inlineSvg }} />;
}
