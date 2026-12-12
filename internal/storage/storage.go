// Package storage abstracts where media bytes live. The MVP implementation is the local
// filesystem (LocalFS); a SeaweedFS/S3 implementation can replace it later. No code outside
// this package may build filesystem paths for media.
//
// Key layout (relative, slash-separated):
//
//	uploads/<videoID>                 original upload (written by the resumable upload store)
//	videos/<videoID>/master.m3u8      HLS master playlist
//	videos/<videoID>/poster.jpg       poster thumbnail
//	videos/<videoID>/posters/<id>.jpg extra posters (compatibility API)
//	videos/<videoID>/<rendition>/...  per-rendition playlist, init segment and media segments
//	videos/<videoID>/audio/<dir>/...  one alternate audio rendition (dir is new for every encode)
//	videos/<videoID>/subs/<dir>/...   one segmented WebVTT subtitle track (new dir per change)
//	uploads/<audioTrackID>            an uploaded extra audio file until it is encoded
package storage

import (
	"context"
	"errors"
	"io"
	"regexp"
	"strconv"
	"strings"
)

// ErrNotFound is returned when a key does not exist.
var ErrNotFound = errors.New("storage: not found")

// ErrInvalidKey is returned for keys that are empty, absolute or try to escape the root.
var ErrInvalidKey = errors.New("storage: invalid key")

// Storage stores media objects by key.
type Storage interface {
	// Put atomically writes r to key (readers never observe a partial object).
	Put(ctx context.Context, key string, r io.Reader) error
	// Open opens key for reading. Returns ErrNotFound if missing.
	Open(ctx context.Context, key string) (io.ReadCloser, error)
	// Delete removes key. Deleting a missing key is not an error.
	Delete(ctx context.Context, key string) error
	// DeletePrefix removes every object under prefix (a "directory").
	DeletePrefix(ctx context.Context, prefix string) error
	// Exists reports whether key exists.
	Exists(ctx context.Context, key string) (bool, error)
	// Size returns the size in bytes of key.
	Size(ctx context.Context, key string) (int64, error)
	// PathFor returns a local filesystem path for key, for tools such as ffprobe that need
	// one. Only supported by LocalFS; other backends return an error.
	PathFor(key string) (string, error)
}

// Keys for well-known objects.
func UploadKey(videoID string) string         { return "uploads/" + videoID }
func VideoPrefix(videoID string) string       { return "videos/" + videoID }
func MasterPlaylistKey(videoID string) string { return VideoPrefix(videoID) + "/master.m3u8" }
func PosterKey(videoID string) string         { return VideoPrefix(videoID) + "/poster.jpg" }

// ExtraPosterKey is an additional poster of the compatibility API (frame or uploaded image).
func ExtraPosterKey(videoID, posterID string) string {
	return VideoPrefix(videoID) + "/posters/" + posterID + ".jpg"
}
func TenantLogoKey(tenantID, contentHash string) string {
	return "tenants/" + tenantID + "/watermark-" + contentHash + ".png"
}
func RenditionKey(videoID, rendition, file string) string {
	return VideoPrefix(videoID) + "/" + rendition + "/" + file
}

// RenditionDir is the directory of a rendition relative to the video: "360p" for the first
// version, "v<N>/360p" for a replaced file (Phase 14: a new version never overwrites files that
// players may have cached).
func RenditionDir(version int32, rendition string) string {
	if version <= 0 {
		return rendition
	}
	return "v" + strconv.Itoa(int(version)) + "/" + rendition
}

// VersionPrefix is the directory of all renditions of a replaced version (N > 0).
func VersionPrefix(videoID string, version int32) string {
	return VideoPrefix(videoID) + "/v" + strconv.Itoa(int(version))
}

// VersionedRenditionKey is RenditionKey for the rendition directory of a version.
func VersionedRenditionKey(videoID string, version int32, rendition, file string) string {
	return VideoPrefix(videoID) + "/" + RenditionDir(version, rendition) + "/" + file
}

// SpritesPrefix is the directory of the hover-preview frames of one version of a video (the
// sheet "sprite.jpg" and its WebVTT index "thumbs.vtt"); SpritesKey a file in it.
func SpritesPrefix(videoID string, version int32) string {
	return VideoPrefix(videoID) + "/sprites/" + strconv.Itoa(int(version))
}
func SpritesKey(videoID string, version int32, file string) string {
	return SpritesPrefix(videoID, version) + "/" + file
}

// AudioPrefix is the directory of one audio rendition; AudioKey a file in it.
func AudioPrefix(videoID, dir string) string    { return VideoPrefix(videoID) + "/audio/" + dir }
func AudioKey(videoID, dir, file string) string { return AudioPrefix(videoID, dir) + "/" + file }

// SubtitlePrefix is the directory of one subtitle track; SubtitleKey a file in it.
func SubtitlePrefix(videoID, dir string) string    { return VideoPrefix(videoID) + "/subs/" + dir }
func SubtitleKey(videoID, dir, file string) string { return SubtitlePrefix(videoID, dir) + "/" + file }

var keySegment = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// ValidateKey rejects keys that could escape the storage root or contain odd characters.
func ValidateKey(key string) error {
	if key == "" || len(key) > 512 || strings.HasPrefix(key, "/") || strings.HasSuffix(key, "/") {
		return ErrInvalidKey
	}
	for _, seg := range strings.Split(key, "/") {
		if seg == "." || seg == ".." || !keySegment.MatchString(seg) {
			return ErrInvalidKey
		}
	}
	return nil
}
