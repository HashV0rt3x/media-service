-- +goose Up
-- Phase 13: alternate audio languages and subtitles. Tracks reference their video through
-- (tenant_id, video_id), so a track can never point at another tenant's video.
ALTER TABLE videos ADD CONSTRAINT videos_tenant_id_key UNIQUE (tenant_id, id);

-- muxed: audio inside every video rendition (videos transcoded before Phase 13);
-- demuxed: video renditions without audio plus one HLS audio rendition per language.
ALTER TABLE videos
    ADD COLUMN audio_layout text NOT NULL DEFAULT 'muxed' CHECK (audio_layout IN ('muxed', 'demuxed')),
    -- source streams that were not published, with a reason (e.g. image-based subtitles)
    ADD COLUMN ignored_streams jsonb NOT NULL DEFAULT '[]';
ALTER TABLE videos ALTER COLUMN audio_layout SET DEFAULT 'demuxed';

CREATE TABLE audio_tracks (
    id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id         uuid        NOT NULL,
    video_id          uuid        NOT NULL,
    language          text        NOT NULL DEFAULT 'und' CHECK (language ~ '^([a-z]{2}|und)$'),
    label             text        NOT NULL CHECK (length(label) BETWEEN 1 AND 64 AND label = btrim(label)
                                                  AND label !~ '[[:cntrl:]"]'),
    -- stream: audio stream N of the source; upload: a separately uploaded file
    source            text        NOT NULL CHECK (source IN ('stream', 'upload')),
    stream_index      integer     CHECK (stream_index >= 0),
    is_default        boolean     NOT NULL DEFAULT false,
    status            text        NOT NULL DEFAULT 'pending'
                      CHECK (status IN ('pending', 'uploading', 'processing', 'ready', 'failed')),
    error             text,
    -- published directory under videos/<video>/audio/ (new name for every encode)
    dir               text        CHECK (dir ~ '^a[0-9a-z]{12}$'),
    codecs            text,
    bitrate_bps       integer,
    channels          integer,
    size_bytes        bigint,
    upload_size_bytes bigint      CHECK (upload_size_bytes > 0),
    duration_seconds  double precision,
    position          integer     NOT NULL DEFAULT 0,
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (tenant_id, video_id) REFERENCES videos (tenant_id, id) ON DELETE CASCADE,
    CHECK ((source = 'stream') = (stream_index IS NOT NULL))
);
CREATE UNIQUE INDEX audio_tracks_one_default ON audio_tracks (video_id) WHERE is_default;
CREATE UNIQUE INDEX audio_tracks_label_uniq ON audio_tracks (video_id, lower(label));
CREATE UNIQUE INDEX audio_tracks_stream_uniq ON audio_tracks (video_id, stream_index);
CREATE INDEX audio_tracks_video_idx ON audio_tracks (video_id, position, created_at);

CREATE TABLE subtitle_tracks (
    id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id         uuid        NOT NULL,
    video_id          uuid        NOT NULL,
    language          text        NOT NULL CHECK (language ~ '^([a-z]{2}|und)$'),
    label             text        NOT NULL CHECK (length(label) BETWEEN 1 AND 64 AND label = btrim(label)
                                                  AND label !~ '[[:cntrl:]"]'),
    source            text        NOT NULL CHECK (source IN ('upload', 'stream')),
    stream_index      integer     CHECK (stream_index >= 0),
    is_default        boolean     NOT NULL DEFAULT false,
    is_forced         boolean     NOT NULL DEFAULT false,
    offset_ms         integer     NOT NULL DEFAULT 0 CHECK (offset_ms BETWEEN -600000 AND 600000),
    -- canonical, sanitised WebVTT (before the offset); published segments are derived from it
    vtt               text        NOT NULL CHECK (length(vtt) <= 8388608),
    cue_count         integer     NOT NULL CHECK (cue_count > 0),
    original_format   text        NOT NULL DEFAULT '',
    original_encoding text        NOT NULL DEFAULT '',
    -- published directory under videos/<video>/subs/; NULL until the video's duration is known
    dir               text        CHECK (dir ~ '^s[0-9a-z]{12}$'),
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (tenant_id, video_id) REFERENCES videos (tenant_id, id) ON DELETE CASCADE
);
CREATE UNIQUE INDEX subtitle_tracks_one_default ON subtitle_tracks (video_id) WHERE is_default;
CREATE UNIQUE INDEX subtitle_tracks_label_uniq ON subtitle_tracks (video_id, lower(label));
CREATE UNIQUE INDEX subtitle_tracks_stream_uniq ON subtitle_tracks (video_id, stream_index);
CREATE INDEX subtitle_tracks_video_idx ON subtitle_tracks (video_id, created_at);

-- Storage prefixes of replaced or deleted tracks; removed by the maintenance job after a grace
-- period so players holding a cached master playlist don't hit 404s.
CREATE TABLE track_garbage (
    prefix       text PRIMARY KEY,
    delete_after timestamptz NOT NULL
);

-- +goose Down
DROP TABLE track_garbage;
DROP TABLE subtitle_tracks;
DROP TABLE audio_tracks;
ALTER TABLE videos DROP COLUMN ignored_streams, DROP COLUMN audio_layout;
ALTER TABLE videos DROP CONSTRAINT videos_tenant_id_key;
