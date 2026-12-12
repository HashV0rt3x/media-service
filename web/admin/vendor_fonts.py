#!/usr/bin/env python3
"""Vendors the admin UI fonts (Phase 19): Inter (variable, weights 100–900) and Space Grotesk 600,
the Google Fonts woff2 subsets, unmodified, with their SIL Open Font License texts. Re-run after
changing the lists below and commit the generated files:

    python -I web/admin/vendor_fonts.py      # a Python with fonttools and brotli (e.g. a venv)

Writes static/fonts/<family>-<subset>.woff2, static/fonts/OFL-<family>.txt and
static/fonts/fonts.css (@font-face rules with unicode-range, plus local fallback faces with the
web fonts' metrics, so the text does not move when the web font arrives). Every download is
checked against its sha256 below, and every character the UI relies on must be in the subset
whose unicode-range serves it, or the script fails: Uzbek Latin with ʻ (U+02BB, in oʻ/gʻ) and
ʼ (U+02BC), Uzbek Cyrillic (Inter only: Space Grotesk has no Cyrillic, headings fall back to
Inter), and the probe texts, which must also come from the preloaded "latin" files alone.
"""

import hashlib
import os
import shutil
import sys
import tempfile
import urllib.request

try:
    from fontTools.ttLib import TTFont  # needs brotli for woff2
except ImportError:
    sys.exit("needs fonttools and brotli: python -m venv v && v/bin/pip install fonttools brotli")

HERE = os.path.dirname(os.path.abspath(__file__))
OUT = os.path.join(HERE, "static", "fonts")

INTER = "https://fonts.gstatic.com/s/inter/v21/"  # Inter 4.001
GROTESK = "https://fonts.gstatic.com/s/spacegrotesk/v22/"  # Space Grotesk 2.000
GOOGLE_FONTS = "https://raw.githubusercontent.com/google/fonts/"

# Google Fonts' unicode-range per subset (the woff2 files are cut along these ranges).
LATIN = ("U+0000-00FF, U+0131, U+0152-0153, U+02BB-02BC, U+02C6, U+02DA, U+02DC, U+0304, U+0308, U+0329, "
         "U+2000-206F, U+20AC, U+2122, U+2191, U+2193, U+2212, U+2215, U+FEFF, U+FFFD")
LATIN_EXT = ("U+0100-02BA, U+02BD-02C5, U+02C7-02CC, U+02CE-02D7, U+02DD-02FF, U+0304, U+0308, U+0329, "
             "U+1D00-1DBF, U+1E00-1E9F, U+1EF2-1EFF, U+2020, U+20A0-20AB, U+20AD-20C4, U+2113, U+2C60-2C7F, U+A720-A7FF")
CYRILLIC = "U+0301, U+0400-045F, U+0490-0491, U+04B0-04B1, U+2116"
CYRILLIC_EXT = "U+0460-052F, U+1C80-1C8A, U+20B4, U+2DE0-2DFF, U+A640-A69F, U+FE2E-FE2F"

# (file, family, CSS font-weight, unicode-range, url, sha256)
FONTS = [
    ("inter-latin.woff2", "Inter", "100 900", LATIN, INTER + "UcC73FwrK3iLTeHuS_nVMrMxCp50SjIa1ZL7.woff2",
     "7607354f1c7c3affaa83d5efbc70b35528d5f4a9d2976f5537c21a5ffc9caa90"),
    ("inter-latin-ext.woff2", "Inter", "100 900", LATIN_EXT, INTER + "UcC73FwrK3iLTeHuS_nVMrMxCp50SjIa25L7SUc.woff2",
     "8bfb02595f5ea5b0869793008207c2b3cd9f8bebb4760c53f761c23c5d80b110"),
    ("inter-cyrillic.woff2", "Inter", "100 900", CYRILLIC, INTER + "UcC73FwrK3iLTeHuS_nVMrMxCp50SjIa0ZL7SUc.woff2",
     "1edcfd00add24ab7d3d5615c581ebcfcb05f18490679092d25ed39551dba086c"),
    ("inter-cyrillic-ext.woff2", "Inter", "100 900", CYRILLIC_EXT, INTER + "UcC73FwrK3iLTeHuS_nVMrMxCp50SjIa2JL7SUc.woff2",
     "3dbdfc81234bd786067d769931f1d0906c68d28680f642b5a3f2de7b46abb0fe"),
    ("space-grotesk-latin.woff2", "Space Grotesk", "600", LATIN,
     GROTESK + "V8mQoQDjQSkFtoMM3T6r8E7mF71Q-gOoraIAEj42VnskPMA.woff2",
     "685bbbf69fa616df1ef81847c85fc76be097ddfb3468ff2257be54511ab3130f"),
    ("space-grotesk-latin-ext.woff2", "Space Grotesk", "600", LATIN_EXT,
     GROTESK + "V8mQoQDjQSkFtoMM3T6r8E7mF71Q-gOoraIAEj42VnsqPMBTTA.woff2",
     "0bdc872e2806e0eb2ecca08221ea0b49d36efd9b9239a5744b81afbc0376e9cf"),
]
LICENSES = [  # (file, url, sha256): google/fonts at the last commit that changed each file
    ("OFL-Inter.txt", GOOGLE_FONTS + "b0928647ba26c8d55548aa19feb2f7aeba622d4a/ofl/inter/OFL.txt",
     "5b9321a4298cfeb6b34354164a1c3afc3db114569984c502b9b35d988fd58c57"),
    ("OFL-SpaceGrotesk.txt", GOOGLE_FONTS + "2861cb7b12f90c0a294a12ed666e381e2211872f/ofl/spacegrotesk/OFL.txt",
     "564ce565c371c5e5bbf286006565a7c9aa55a9f56e7ca58d56e05d649dd61a72"),
]

PROBES = ["Oʻzbekiston, gʻalaba", "Maʼlumotlar"]  # also drawn by e2e/oqim_e2e.py, which checks no fallback is used
UZ_LATIN = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyzʻʼ0123456789 .,:;!?'\"()[]/-–—…«»“”‘’%+·•×№"
UZ_CYRILLIC = "АБВГДЕЁЖЗИЙКЛМНОПРСТУФХЦЧШЪЬЭЮЯабвгдеёжзийклмнопрстуфхцчшъьэюяЎўҚқҒғҲҳ"
REQUIRED = {"Inter": UZ_LATIN + UZ_CYRILLIC, "Space Grotesk": UZ_LATIN.replace("№", "")}

# Local fallback faces with the web fonts' metrics (size-adjust from the mean advance width of a
# sample of the panel's Uzbek and English text, ascent/descent from hhea; fontTools, against
# Liberation Sans, which has Arial's metrics). The Space Grotesk fallback covers only the Latin
# ranges, so Cyrillic in headings goes on to Inter instead of Arial.
ARIAL = 'local("Arial"), local("ArialMT"), local("Liberation Sans"), local("LiberationSans-Regular")'
ARIAL_BOLD = 'local("Arial Bold"), local("Arial-BoldMT"), local("Liberation Sans Bold"), local("LiberationSans-Bold")'
FALLBACKS = [  # (family, weight, src, size-adjust, ascent, descent, unicode-range or "")
    ("Inter Fallback", "100 500", ARIAL, "106.09%", "91.32%", "22.74%", ""),
    ("Inter Fallback", "600 900", ARIAL_BOLD, "101.14%", "95.79%", "23.85%", ""),
    ("Space Grotesk Fallback", "600", ARIAL_BOLD, "100.17%", "98.23%", "29.15%", LATIN + ", " + LATIN_EXT),
]


def ranges(spec):
    out = []
    for part in spec.split(","):
        a, _, b = part.strip()[2:].partition("-")
        out.append((int(a, 16), int(b or a, 16)))
    return out


def covers(spec, cp):
    return any(a <= cp <= b for a, b in ranges(spec))


def fetch(url, sha, dst):
    with urllib.request.urlopen(url, timeout=60) as r:
        data = r.read()
    got = hashlib.sha256(data).hexdigest()
    if got != sha:
        sys.exit(f"sha256 mismatch for {url}:\n  want {sha}\n  got  {got}")
    with open(dst, "wb") as f:
        f.write(data)


def check(tmp):
    cmaps = {}
    for name, family, weight, urange, _, _ in FONTS:
        font = TTFont(os.path.join(tmp, name))
        cmaps[name] = font.getBestCmap()
        if family == "Inter":
            axes = {a.axisTag: a for a in font["fvar"].axes} if "fvar" in font else {}
            if "wght" not in axes or axes["wght"].minValue > 400 or axes["wght"].maxValue < 600:
                sys.exit(f"{name}: not a variable font with weights 400–600")
        elif "fvar" in font or font["OS/2"].usWeightClass != int(weight):
            sys.exit(f"{name}: not the static {weight} instance")
    for family, chars in REQUIRED.items():
        for ch in sorted(set(chars)):
            cp = ord(ch)
            serving = [n for n, f, _, r, _, _ in FONTS if f == family and covers(r, cp)]
            if not serving:
                sys.exit(f"{family}: no subset's unicode-range covers {ch!r} U+{cp:04X}")
            for n in serving:
                if cp not in cmaps[n]:
                    sys.exit(f"{family}: {n} serves {ch!r} U+{cp:04X} but has no glyph for it")
    for probe in PROBES:
        for family in REQUIRED:
            latin = next(n for n, f, _, _, _, _ in FONTS if f == family and n.endswith("-latin.woff2"))
            missing = [c for c in probe if not covers(LATIN, ord(c)) or ord(c) not in cmaps[latin]]
            if missing:
                sys.exit(f"{family}: {probe!r} needs more than {latin}: {missing}")


def css():
    lines = ["/* Generated by web/admin/vendor_fonts.py: do not edit. Inter and Space Grotesk (unmodified Google",
             "   Fonts subsets), SIL Open Font License 1.1: OFL-Inter.txt, OFL-SpaceGrotesk.txt. */"]
    for name, family, weight, urange, _, _ in FONTS:
        lines.append(f'@font-face {{ font-family: "{family}"; font-style: normal; font-weight: {weight}; font-display: swap;\n'
                     f'  src: url("{name}") format("woff2");\n  unicode-range: {urange}; }}')
    lines.append("/* Local faces with the metrics of the web fonts: the text keeps its size and position while they load. */")
    for family, weight, src, size, asc, desc, urange in FALLBACKS:
        tail = f"\n  unicode-range: {urange};" if urange else ""
        lines.append(f'@font-face {{ font-family: "{family}"; font-style: normal; font-weight: {weight}; src: {src};\n'
                     f"  size-adjust: {size}; ascent-override: {asc}; descent-override: {desc}; line-gap-override: 0%;{tail} }}")
    return "\n".join(lines) + "\n"


def main():
    with tempfile.TemporaryDirectory() as tmp:
        for name, _, _, _, url, sha in FONTS:
            fetch(url, sha, os.path.join(tmp, name))
        for name, url, sha in LICENSES:
            fetch(url, sha, os.path.join(tmp, name))
        check(tmp)
        if os.path.isdir(OUT):
            shutil.rmtree(OUT)
        os.makedirs(OUT)
        for name in [f[0] for f in FONTS] + [lic[0] for lic in LICENSES]:
            shutil.copy(os.path.join(tmp, name), os.path.join(OUT, name))
    with open(os.path.join(OUT, "fonts.css"), "w", encoding="utf-8") as f:
        f.write(css())
    for name in sorted(os.listdir(OUT)):
        print(f"{os.path.getsize(os.path.join(OUT, name)):>8}  static/fonts/{name}")


if __name__ == "__main__":
    main()
