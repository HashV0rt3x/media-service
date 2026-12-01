package docsgen

// lifecycleSVG is the status diagram (native status → Kinescope-compatible status). Inline SVG
// with presentation attributes only (no style attributes: CSP).
const lifecycleSVG = `<figure class="diagram"><svg viewBox="0 0 760 210" role="img" aria-labelledby="lc-t lc-d" xmlns="http://www.w3.org/2000/svg">
<title id="lc-t">Video status lifecycle</title>
<desc id="lc-d">created, uploading, uploaded, processing, then ready (partial, then complete) or failed</desc>
<defs><marker id="arr" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse"><path d="M0,0 L10,5 L0,10 z" class="d-arrow"/></marker></defs>
<g class="d-box"><rect x="10" y="40" width="110" height="44" rx="8"/><rect x="150" y="40" width="110" height="44" rx="8"/><rect x="290" y="40" width="110" height="44" rx="8"/><rect x="430" y="40" width="110" height="44" rx="8"/><rect x="590" y="10" width="160" height="44" rx="8"/><rect x="590" y="70" width="160" height="44" rx="8"/><rect x="590" y="140" width="160" height="44" rx="8" class="d-fail"/></g>
<g class="d-text" text-anchor="middle"><text x="65" y="60">created</text><text x="205" y="60">uploading</text><text x="345" y="60">uploaded</text><text x="485" y="60">processing</text><text x="670" y="30">ready (partial)</text><text x="670" y="90">ready</text><text x="670" y="160">failed</text></g>
<g class="d-sub" text-anchor="middle"><text x="65" y="77">pending</text><text x="205" y="77">uploading</text><text x="345" y="77">pre-processing</text><text x="485" y="77">processing</text><text x="670" y="47">done*</text><text x="670" y="107">done</text><text x="670" y="177">error / aborted</text></g>
<g class="d-line" marker-end="url(#arr)" fill="none"><path d="M120 62 H148"/><path d="M260 62 H288"/><path d="M400 62 H428"/><path d="M540 55 L588 34"/><path d="M670 54 V68"/><path d="M540 70 L588 160"/></g>
</svg><figcaption><span class="l-uz">Yuqori qator — asosiy API holati, pastki qator — Kinescope bilan mos API holati. * <code>compat_strict_done</code> yoqilgan bo'lsa <code>processing</code>.</span><span class="l-en">Upper line — native status, lower line — Kinescope-compatible status. * <code>processing</code> when <code>compat_strict_done</code> is on.</span></figcaption></figure>`
