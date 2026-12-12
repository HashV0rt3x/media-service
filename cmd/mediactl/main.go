// Command mediactl is the operator CLI: database migrations, tenants and API keys.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
)

const usage = `usage: mediactl <command> [args]

commands:
  migrate up|down|down-all|status   apply / roll back database migrations
  tenant create --name N [--domains a.uz,*.a.uz] [--max-upload-bytes] [--max-duration-seconds] [--quota-bytes]
  tenant list | set-domains --id ID --domains ... | set-limits --id ID ...
  tenant set-watermark --id ID --file logo.png [--position top-right] [--opacity 0.6] [--scale 0.12] | --clear
  apikey create --tenant ID [--name N]   prints the key once
  apikey list --tenant ID | revoke --id KEYID
  compat-token create --tenant ID [--name N] [--scopes read,write,delete]   prints the token once
  compat-token list [--tenant ID] | revoke --id TOKENID   (Kinescope-compatible API tokens)
  tenant set-compat --id ID [--strict-done] [--stable-hls-link] [--tokenless-embed]
  tenant set-hls-lock --id ID --on|--off   HLS origin lock: links work only in our player (ADR 0018)
  import kinescope --tenant ID [--apply] [--project ID,…] [--rps 5] [--report f.json]
                                   copy a Kinescope workspace (KINESCOPE_API_TOKEN env); dry run by default
  admin create --email E [--name N]      create an admin (password from stdin)
  admin list | unlock --email E | reset-2fa --email E | set-password --email E
  sprites backfill [--tenant ID] [--batch 500] [--dry-run]
                                   queue hover-preview frames for ready videos without them (resumable)
  demo-init                        idempotent demo setup (admin, tenant, API key, sample video)
  dev-cert [--dir D] [--hosts H]   self-signed certificate for local HTTPS
  upload --file F [--base-url URL] [--title T] [--video ID] [--stop-after-bytes N]
                                   upload via the public API (MEDIA_API_KEY env), resumable
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:])
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, usage)
		return fmt.Errorf("missing command")
	}
	switch args[0] {
	case "migrate":
		return cmdMigrate(ctx, args[1:])
	case "tenant":
		return cmdTenant(ctx, args[1:])
	case "apikey":
		return cmdAPIKey(ctx, args[1:])
	case "compat-token":
		return cmdCompatToken(ctx, args[1:])
	case "import":
		return cmdImport(ctx, args[1:])
	case "admin":
		return cmdAdmin(ctx, args[1:])
	case "sprites":
		return cmdSprites(ctx, args[1:])
	case "demo-init":
		return cmdDemoInit(ctx, args[1:])
	case "dev-cert":
		return cmdDevCert(args[1:])
	case "upload":
		return cmdUpload(ctx, args[1:])
	case "help", "-h", "--help":
		fmt.Print(usage)
		return nil
	default:
		fmt.Fprint(os.Stderr, usage)
		return fmt.Errorf("unknown command %q", args[0])
	}
}
