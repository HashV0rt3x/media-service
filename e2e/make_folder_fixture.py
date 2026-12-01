#!/usr/bin/env python3
"""Builds the nested course folder used by e2e/folder_upload_e2e.py:

    python3 -I e2e/make_folder_fixture.py OUT_DIR

OUT_DIR/Kurs/… gets 20 short videos in five containers (mp4, mov, mkv, webm, avi) spread over
three nesting levels plus one ~20 MB video (katta-video.mp4, several 8 MiB tus chunks, for the
interrupted-upload test) — 21 videos — and 6 non-video files that must be skipped. Needs ffmpeg.
"""

import os
import subprocess
import sys

VIDEOS = {
    "01-Kirish": ["1-dars Tanishuv.mp4", "2-dars Xavfsizlik.mp4", "3-dars Asboblar.mov"],
    "02-Motorlar": ["Motor turlari.mp4", "Servo motor.mov", "Qadamli motor.mkv", "PWM boshqaruv.webm"],
    "02-Motorlar/Amaliyot": ["Ulash.mkv", "Sinov.webm", "Xatolar.mp4"],
    "03-Sensorlar": ["Ultratovush.mp4", "Infraqizil.avi", "Harorat.mov", "Yorugʻlik.mp4"],
    "03-Sensorlar/Qoʻshimcha/Chuqur": ["Kalibrlash.mp4", "Shovqin filtri.webm"],
    "04-Yakun": ["Loyiha.mp4", "Taqdimot.mkv", "Savollar.mp4", "Xulosa.mov"],
}
OTHER = {
    "01-Kirish/izohlar.txt": b"Dars rejasi\n",
    "02-Motorlar/slaydlar.pdf": b"%PDF-1.4\n% not really\n",
    "02-Motorlar/muqova.jpg": b"\xff\xd8\xff\xe0 not really a jpeg",
    "04-Yakun/README.md": b"# Yakun\n",
    "03-Sensorlar/Qoʻshimcha/jadval.csv": b"a,b\n1,2\n",
    "Thumbs.db": b"\x00" * 64,
}

CODEC = {".mp4": ["-c:v", "mpeg4", "-q:v", "8"], ".mov": ["-c:v", "mpeg4", "-q:v", "8"], ".mkv": ["-c:v", "mpeg4", "-q:v", "8"],
         ".avi": ["-c:v", "mpeg4", "-q:v", "8"], ".webm": ["-c:v", "libvpx", "-b:v", "200k"]}


def ffmpeg(args):
    subprocess.run(["ffmpeg", "-hide_banner", "-loglevel", "error", "-y"] + args, check=True)


def main():
    if len(sys.argv) != 2:
        sys.exit(__doc__)
    root = os.path.join(sys.argv[1], "Kurs")
    n = 0
    for d, names in VIDEOS.items():
        os.makedirs(os.path.join(root, d), exist_ok=True)
        for name in names:
            n += 1
            ext = os.path.splitext(name)[1]
            ffmpeg(["-f", "lavfi", "-i", f"testsrc=size=320x180:rate=15:duration=2", "-f", "lavfi", "-i", f"sine=frequency={300 + n * 20}:duration=2",
                    "-shortest", "-pix_fmt", "yuv420p"] + CODEC[ext] + (["-c:a", "libopus"] if ext == ".webm" else ["-c:a", "aac"])
                   + [os.path.join(root, d, name)])
    for rel, data in OTHER.items():
        p = os.path.join(root, rel)
        os.makedirs(os.path.dirname(p), exist_ok=True)
        with open(p, "wb") as f:
            f.write(data)
    # ~20 MB: three 8 MiB chunks, so an interrupted upload has a non-zero offset to resume from
    ffmpeg(["-f", "lavfi", "-i", "testsrc2=size=1280x720:rate=30:duration=12", "-pix_fmt", "yuv420p", "-c:v", "mpeg4",
            "-b:v", "14M", "-maxrate", "14M", "-bufsize", "4M", os.path.join(root, "katta-video.mp4")])
    n += 1
    size = os.path.getsize(os.path.join(root, "katta-video.mp4"))
    print(f"{root}: {n} videos, {len(OTHER)} other files, katta-video.mp4 = {size / 1e6:.1f} MB")


if __name__ == "__main__":
    main()
