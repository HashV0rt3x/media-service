// Package tracks owns a video's alternate audio and subtitle tracks and the HLS master
// playlist that ties them to the video renditions. The api (track changes) and the worker
// (transcodes, audio encodes) both write the master playlist through it, serialised per video.
package tracks

import (
	"fmt"
	"strings"
)

// Group IDs in the master playlist.
const (
	AudioGroup    = "aud"
	SubtitleGroup = "subs"
)

// MediaPlaylist is the media playlist name inside every rendition/track directory.
const MediaPlaylist = "index.m3u8"

// Variant is one video rendition in the master playlist.
type Variant struct {
	Dir       string // directory relative to the master ("360p")
	Width     int
	Height    int
	Bandwidth int    // bits/s including the largest audio track
	Codecs    string // complete CODECS value (video and audio)
}

// Media is one EXT-X-MEDIA entry (alternate audio or subtitles).
type Media struct {
	Language string
	Name     string
	URI      string // relative ("audio/a…/index.m3u8")
	Default  bool
	Forced   bool // subtitles only
	Channels int  // audio only
}

// quoted makes a value safe for an HLS quoted-string (no quotes, no line breaks).
func quoted(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '"' || r == '\n' || r == '\r' || r < 0x20 {
			return -1
		}
		return r
	}, s)
}

func yesNo(b bool) string {
	if b {
		return "YES"
	}
	return "NO"
}

// Master renders the master playlist. Every URI is relative, so the signed path prefix of the
// request is inherited by all renditions, tracks and segments.
func Master(vs []Variant, audio, subs []Media) []byte {
	var b strings.Builder
	b.WriteString("#EXTM3U\n#EXT-X-VERSION:7\n#EXT-X-INDEPENDENT-SEGMENTS\n")
	for _, a := range audio {
		fmt.Fprintf(&b, "#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID=\"%s\",LANGUAGE=\"%s\",NAME=\"%s\",DEFAULT=%s,AUTOSELECT=YES,CHANNELS=\"%d\",URI=\"%s\"\n",
			AudioGroup, quoted(a.Language), quoted(a.Name), yesNo(a.Default), max(a.Channels, 1), quoted(a.URI))
	}
	for _, s := range subs {
		fmt.Fprintf(&b, "#EXT-X-MEDIA:TYPE=SUBTITLES,GROUP-ID=\"%s\",LANGUAGE=\"%s\",NAME=\"%s\",DEFAULT=%s,AUTOSELECT=YES,FORCED=%s,URI=\"%s\"\n",
			SubtitleGroup, quoted(s.Language), quoted(s.Name), yesNo(s.Default), yesNo(s.Forced), quoted(s.URI))
	}
	for _, v := range vs {
		fmt.Fprintf(&b, "#EXT-X-STREAM-INF:BANDWIDTH=%d,RESOLUTION=%dx%d,CODECS=\"%s\"", v.Bandwidth, v.Width, v.Height, quoted(v.Codecs))
		if len(audio) > 0 {
			fmt.Fprintf(&b, ",AUDIO=\"%s\"", AudioGroup)
		}
		if len(subs) > 0 {
			fmt.Fprintf(&b, ",SUBTITLES=\"%s\"", SubtitleGroup)
		}
		fmt.Fprintf(&b, "\n%s/%s\n", v.Dir, MediaPlaylist)
	}
	return []byte(b.String())
}
