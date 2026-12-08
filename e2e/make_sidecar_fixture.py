"""Builds the "Tillar" folder for e2e/sidecar_upload_e2e.py (Phase 13):

  python3 e2e/make_sidecar_fixture.py /path/to/fixture   →  /path/to/fixture/Tillar/...

Two short videos with sidecars that must be matched by name, and sidecars that must be skipped
with a reason (no video of that name, no language code, unknown language code).
"""

import os
import subprocess
import sys

SRT_UZ = "1\n00:00:00,500 --> 00:00:03,000\nOʻzbekcha: gʻalaba va maʼlumot\n"
SRT_RU = "1\r\n00:00:00,500 --> 00:00:03,000\r\nПривет из папки\r\n"
VTT_UZ = "WEBVTT\n\n00:00.500 --> 00:03.000\nIkkinchi dars\n"


def ffmpeg(args):
    subprocess.run(["ffmpeg", "-hide_banner", "-loglevel", "error", "-y"] + args, check=True)


def main():
    root = os.path.join(sys.argv[1], "Tillar")
    os.makedirs(root, exist_ok=True)
    for name, freq in (("1-dars.mp4", 440), ("2-dars.mp4", 550)):
        ffmpeg(["-f", "lavfi", "-i", "testsrc2=size=320x180:rate=25:duration=5", "-f", "lavfi", "-i", f"sine=frequency={freq}:duration=5",
                "-c:v", "mpeg4", "-q:v", "8", "-c:a", "aac", "-b:a", "48k", "-shortest", os.path.join(root, name)])
    ffmpeg(["-f", "lavfi", "-i", "sine=frequency=660:duration=5", "-c:a", "aac", "-b:a", "48k", os.path.join(root, "1-dars.ru.m4a")])
    files = {
        "1-dars.uz.srt": SRT_UZ.encode("utf-8"),
        "1-dars.ru.srt": SRT_RU.encode("windows-1251"),
        "2-dars.uz.vtt": VTT_UZ.encode("utf-8"),
        "2-dars.srt": SRT_UZ.encode("utf-8"),      # no language code: the language chosen on the page
        "3-dars.uz.srt": SRT_UZ.encode("utf-8"),   # no video "3-dars": skipped
        "izoh.srt": SRT_UZ.encode("utf-8"),        # no video "izoh": skipped
        "1-dars.xx.srt": SRT_UZ.encode("utf-8"),   # unknown language: skipped
        "readme.txt": b"not a video\n",            # not a video: skipped
    }
    for name, data in files.items():
        with open(os.path.join(root, name), "wb") as f:
            f.write(data)
    print(f"{root}: 2 videos, 5 matching sidecars, 4 files to skip")


if __name__ == "__main__":
    main()
