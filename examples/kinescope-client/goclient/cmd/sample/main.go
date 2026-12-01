// Command sample runs the Kinescope API walkthrough of package goclient.
//
//	KINESCOPE_API=https://api.kinescope.io KINESCOPE_UPLOADER=https://uploader.kinescope.io \
//	KINESCOPE_TOKEN=<uuid> SAMPLE_VIDEO=lesson.mp4 [SAMPLE_SUBTITLE=lesson.srt] go run ./examples/kinescope-client/goclient/cmd/sample
//
// Only the two base URLs and the token decide which provider is used.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"

	"media-service/examples/kinescope-client/goclient"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	video, err := os.ReadFile(os.Getenv("SAMPLE_VIDEO")) // #nosec G304,G703 -- a file the operator names
	if err != nil {
		fmt.Fprintln(os.Stderr, "SAMPLE_VIDEO:", err)
		os.Exit(2)
	}
	var sub []byte
	if p := os.Getenv("SAMPLE_SUBTITLE"); p != "" {
		if sub, err = os.ReadFile(p); err != nil { // #nosec G304,G703 -- a file the operator names
			fmt.Fprintln(os.Stderr, "SAMPLE_SUBTITLE:", err)
			os.Exit(2)
		}
	}
	res, err := goclient.Run(ctx, goclient.Config{API: os.Getenv("KINESCOPE_API"), Uploader: os.Getenv("KINESCOPE_UPLOADER"),
		Token: os.Getenv("KINESCOPE_TOKEN"), Video: video, Subtitle: sub, Log: os.Stdout})
	if err != nil {
		fmt.Fprintln(os.Stderr, "FAILED:", err)
		os.Exit(1)
	}
	fmt.Printf("OK: %d steps; embed_link %s\n", len(res.Steps), res.EmbedLink)
}
