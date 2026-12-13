"""Media for the Phase 17 design preview (run on the host by e2e/run_admin_stack.sh as SEED_CMD,
after e2e/v3_preview_seed.sql or e2e/v4_seed.sql): a course-cover poster for every video with
has_poster, a 6-second playable HLS (fMP4) for the ready top-level videos (every ready video with
PREVIEW_HLS=all), and a hover-preview frame sheet of 20 frames (the worker's layout: 160x90 tiles,
10 per row) for every ready video, written to the stack's media dir in the storage layout
(videos/<id>/poster.jpg, master.m3u8, sprites/<version>/sprite.jpg) and recorded in
videos.sprite_version / sprite_count.

Env: MEDIA_ROOT (the stack's media dir), PG_CONTAINER (the stack's Postgres container).
Needs: podman, ffmpeg with drawtext and libx264 or libopenh264, the Liberation Sans font (Fedora's
liberation-sans-fonts or Debian's and Ubuntu's fonts-liberation).
"""

import hashlib
import os
import subprocess
import sys
import tempfile

MEDIA = os.environ["MEDIA_ROOT"]
PG = os.environ["PG_CONTAINER"]
FONT = next((p for p in ("/usr/share/fonts/liberation-sans-fonts/LiberationSans-Bold.ttf",  # Fedora
                         "/usr/share/fonts/truetype/liberation/LiberationSans-Bold.ttf")  # Debian, Ubuntu
             if os.path.exists(p)), None) or sys.exit("preview_media: no LiberationSans-Bold.ttf")
# Fedora's ffmpeg has libopenh264, Debian's and Ubuntu's libx264
H264 = "libx264" if " libx264 " in subprocess.run(["ffmpeg", "-hide_banner", "-encoders"], check=True,
                                                 capture_output=True, text=True).stdout else "libopenh264"
# gradient pairs (dark enough for white text: every pair keeps white at >= 4.5:1)
PALETTE = [("0x0a3d91", "0x0a64e0"), ("0x5b21b6", "0x7c3aed"), ("0x0f5e4a", "0x0d9488"), ("0x9a3412", "0xea580c"),
           ("0x831843", "0xdb2777"), ("0x1e3a5f", "0x0369a1"), ("0x3f3f46", "0x52525b"), ("0x14532d", "0x16a34a")]


def rows():
    q = ("SELECT v.id, v.title, coalesce(f.name, ''), v.status, (v.folder_id IS NULL)::text, v.version FROM videos v "
         "LEFT JOIN folders f ON f.id = v.folder_id WHERE v.has_poster AND v.deleted_at IS NULL ORDER BY v.title")
    out = subprocess.run(["podman", "exec", "-i", PG, "psql", "-U", "postgres", "-qAt", "-F", "\t", "-c", q],
                         check=True, capture_output=True, text=True).stdout
    return [line.split("\t") for line in out.splitlines() if line]


def colors(key):
    return PALETTE[int(hashlib.sha256(key.encode()).hexdigest(), 16) % len(PALETTE)]


def poster(vid, title, course, tmp):
    d = os.path.join(MEDIA, "videos", vid)
    os.makedirs(d, exist_ok=True)
    c0, c1 = colors(course or title)
    tfile, cfile = os.path.join(tmp, vid + ".t"), os.path.join(tmp, vid + ".c")
    with open(tfile, "w", encoding="utf-8") as f:
        f.write(title)
    with open(cfile, "w", encoding="utf-8") as f:
        f.write((course or "Media kurs").upper())
    size = 64 if len(title) <= 20 else 52 if len(title) <= 28 else 42
    vf = ",".join([
        f"drawbox=x=64:y=ih-{size}-150:w=72:h=8:color=white@0.85:t=fill",
        f"drawtext=fontfile={FONT}:textfile={cfile}:fontsize=26:fontcolor=white@0.78:x=64:y=64",
        f"drawtext=fontfile={FONT}:textfile={tfile}:fontsize={size}:fontcolor=white:x=64:y=h-th-104:shadowcolor=black@0.3:shadowy=2",
    ])
    src = f"gradients=s=1280x720:c0={c0}:c1={c1}:x0=0:y0=0:x1=1280:y1=720:nb_colors=2:speed=0.0001"
    subprocess.run(["ffmpeg", "-v", "error", "-y", "-f", "lavfi", "-i", src, "-vf", vf, "-frames:v", "1", "-q:v", "3",
                    os.path.join(d, "poster.jpg")], check=True)
    return d


def hls(d):
    subprocess.run(["ffmpeg", "-v", "error", "-y", "-loop", "1", "-framerate", "25", "-i", os.path.join(d, "poster.jpg"),
                    "-f", "lavfi", "-i", "anullsrc=r=48000:cl=stereo", "-t", "6", "-vf", "scale=1280:720,format=yuv420p",
                    "-c:v", H264, "-b:v", "1500k", "-g", "50", "-c:a", "aac", "-b:a", "64k",
                    "-f", "hls", "-hls_time", "2", "-hls_playlist_type", "vod", "-hls_segment_type", "fmp4",
                    "-hls_fmp4_init_filename", "init.mp4", "-hls_segment_filename", os.path.join(d, "seg_%03d.m4s"),
                    "-master_pl_name", "master.m3u8", os.path.join(d, "index.m3u8")], check=True)


SPRITE_FRAMES = 20


def sprites(d, version):
    """20 frames of the poster with a moving marker and the frame time, tiled like the worker does."""
    out = os.path.join(d, "sprites", version)
    os.makedirs(out, exist_ok=True)
    vf = ",".join([
        "scale=640:360",
        "drawbox=x=0:y=ih-18:w=iw:h=18:color=black@0.45:t=fill",
        f"drawtext=fontfile={FONT}:text='%{{eif\\:t*7\\:d}} s':fontsize=64:fontcolor=white:x=(w-tw)*t/{SPRITE_FRAMES - 1}:y=h-th-40:box=1:boxcolor=black@0.45:boxborderw=10",
        "scale=160:90", "tile=10x2",
    ])
    subprocess.run(["ffmpeg", "-v", "error", "-y", "-loop", "1", "-framerate", "1", "-t", str(SPRITE_FRAMES), "-i", os.path.join(d, "poster.jpg"),
                    "-vf", vf, "-frames:v", "1", "-q:v", "4", os.path.join(out, "sprite.jpg")], check=True)
    return SPRITE_FRAMES


def main():
    n, done = 0, []
    with tempfile.TemporaryDirectory() as tmp:
        for vid, title, course, status, top, version in rows():
            d = poster(vid, title, course, tmp)
            if status == "ready" and (top == "true" or os.environ.get("PREVIEW_HLS") == "all"):
                hls(d)
            if status == "ready":
                done.append((vid, version, sprites(d, version)))
            n += 1
    if done:
        sql = ";".join(f"UPDATE videos SET sprite_version = {int(v)}, sprite_count = {int(c)} WHERE id = '{vid}'" for vid, v, c in done if len(vid) == 36)
        subprocess.run(["podman", "exec", "-i", PG, "psql", "-U", "postgres", "-qAt", "-c", sql], check=True, capture_output=True)
    print(f"preview media: {n} posters, {len(done)} frame sheets", file=sys.stderr)


if __name__ == "__main__":
    main()
