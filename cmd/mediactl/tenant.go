package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	"media-service/internal/auth"
	"media-service/internal/config"
	"media-service/internal/db"
	"media-service/internal/storage"
	"media-service/internal/tenant"
)

func openQueries(ctx context.Context) (*db.Queries, func(), error) {
	cfg, err := config.Load(config.RoleCLI)
	if err != nil {
		return nil, nil, err
	}
	pool, err := db.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		return nil, nil, err
	}
	return db.New(pool), pool.Close, nil
}

func printJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func splitList(s string) []string {
	out := []string{}
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func cmdTenant(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New("usage: mediactl tenant create|list|set-domains|set-limits|set-watermark|set-compat|set-hls-lock")
	}
	q, closeDB, err := openQueries(ctx)
	if err != nil {
		return err
	}
	defer closeDB()

	switch args[0] {
	case "create":
		fs := flag.NewFlagSet("tenant create", flag.ContinueOnError)
		name := fs.String("name", "", "tenant name (required)")
		domains := fs.String("domains", "", "comma-separated hostnames allowed to embed, e.g. lms.example.uz,*.example.uz")
		maxUpload := fs.Int64("max-upload-bytes", 5<<30, "max size of one upload")
		maxDur := fs.Int("max-duration-seconds", 4*3600, "max video duration")
		quota := fs.Int64("quota-bytes", 1<<40, "total storage quota")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if *name == "" {
			return errors.New("--name is required")
		}
		ds, err := tenant.NormalizeDomains(splitList(*domains))
		if err != nil {
			return err
		}
		t, err := q.CreateTenant(ctx, db.CreateTenantParams{
			Name: *name, AllowedDomains: ds, MaxUploadBytes: *maxUpload,
			MaxDurationSeconds: int32(*maxDur), StorageQuotaBytes: *quota, // #nosec G115 -- operator input
		})
		if err != nil {
			return fmt.Errorf("create tenant: %w", err)
		}
		return printJSON(t)
	case "list":
		ts, err := q.ListTenants(ctx)
		if err != nil {
			return err
		}
		return printJSON(ts)
	case "set-domains":
		fs := flag.NewFlagSet("tenant set-domains", flag.ContinueOnError)
		id := fs.String("id", "", "tenant id")
		domains := fs.String("domains", "", "comma-separated hostnames")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		ds, err := tenant.NormalizeDomains(splitList(*domains))
		if err != nil {
			return err
		}
		t, err := q.UpdateTenantDomains(ctx, db.UpdateTenantDomainsParams{ID: *id, AllowedDomains: ds})
		if err != nil {
			return err
		}
		return printJSON(t)
	case "set-limits":
		fs := flag.NewFlagSet("tenant set-limits", flag.ContinueOnError)
		id := fs.String("id", "", "tenant id")
		maxUpload := fs.Int64("max-upload-bytes", 5<<30, "max size of one upload")
		maxDur := fs.Int("max-duration-seconds", 4*3600, "max video duration")
		quota := fs.Int64("quota-bytes", 1<<40, "total storage quota")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		t, err := q.UpdateTenantLimits(ctx, db.UpdateTenantLimitsParams{
			ID: *id, MaxUploadBytes: *maxUpload, MaxDurationSeconds: int32(*maxDur), StorageQuotaBytes: *quota, // #nosec G115
		})
		if err != nil {
			return err
		}
		return printJSON(t)
	case "set-watermark":
		return cmdSetWatermark(ctx, q, args[1:])
	case "set-compat":
		return cmdTenantSetCompat(ctx, q, args[1:])
	case "set-hls-lock":
		return cmdTenantSetHLSLock(ctx, q, args[1:])
	default:
		return fmt.Errorf("unknown tenant action %q", args[0])
	}
}

// cmdSetWatermark stores a validated, re-encoded PNG logo that the worker burns into every
// rendition of the tenant's future videos (existing videos are not re-encoded).
func cmdSetWatermark(ctx context.Context, q *db.Queries, args []string) error {
	fs := flag.NewFlagSet("tenant set-watermark", flag.ContinueOnError)
	id := fs.String("id", "", "tenant id")
	file := fs.String("file", "", "PNG logo (max 2 MiB, 2048x2048)")
	pos := fs.String("position", "top-right", "top-left|top-right|bottom-left|bottom-right")
	opacity := fs.Float64("opacity", 0.6, "0 < opacity <= 1")
	scale := fs.Float64("scale", 0.12, "logo width as a fraction of the video width (0.02-0.5)")
	clear := fs.Bool("clear", false, "remove the burned-in watermark")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *id == "" {
		return errors.New("--id is required")
	}
	if !tenant.ValidPosition(*pos) || *opacity <= 0 || *opacity > 1 || *scale < 0.02 || *scale > 0.5 {
		return errors.New("invalid --position, --opacity or --scale")
	}
	p := db.SetTenantBurninParams{ID: *id, BurninPosition: *pos, BurninOpacity: float32(*opacity), BurninScale: float32(*scale)}
	if !*clear {
		if *file == "" {
			return errors.New("--file is required (or --clear)")
		}
		cfg, err := config.Load(config.RoleCLI)
		if err != nil {
			return err
		}
		store, err := storage.NewLocalFS(cfg.MediaRoot)
		if err != nil {
			return err
		}
		f, err := os.Open(*file) // #nosec G304 -- operator-supplied path
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		png, hash, err := tenant.PrepareLogo(f)
		if err != nil {
			return err
		}
		key := storage.TenantLogoKey(*id, hash)
		if err := store.Put(ctx, key, bytes.NewReader(png)); err != nil {
			return err
		}
		p.BurninLogoKey = &key
	}
	t, err := q.SetTenantBurnin(ctx, p)
	if err != nil {
		return fmt.Errorf("update tenant: %w", err)
	}
	return printJSON(t)
}

func cmdAPIKey(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New("usage: mediactl apikey create|list|revoke")
	}
	q, closeDB, err := openQueries(ctx)
	if err != nil {
		return err
	}
	defer closeDB()

	fs := flag.NewFlagSet("apikey", flag.ContinueOnError)
	tenantID := fs.String("tenant", "", "tenant id")
	name := fs.String("name", "", "key name/description")
	id := fs.String("id", "", "api key id (revoke)")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	switch args[0] {
	case "create":
		if *tenantID == "" {
			return errors.New("--tenant is required")
		}
		key, prefix, hash, err := auth.NewAPIKey()
		if err != nil {
			return err
		}
		row, err := q.CreateAPIKey(ctx, db.CreateAPIKeyParams{TenantID: *tenantID, Name: *name, Prefix: prefix, KeyHash: hash})
		if err != nil {
			return fmt.Errorf("create api key: %w", err)
		}
		fmt.Fprintln(os.Stderr, "Store this key now; it cannot be shown again.")
		return printJSON(map[string]string{"id": row.ID, "tenant_id": row.TenantID, "name": row.Name, "api_key": key})
	case "list":
		rows, err := q.ListAPIKeys(ctx, *tenantID)
		if err != nil {
			return err
		}
		type keyView struct {
			ID, Name, Prefix string
			CreatedAt        any
			LastUsedAt       any
			RevokedAt        any
		}
		out := make([]keyView, 0, len(rows))
		for _, r := range rows {
			out = append(out, keyView{ID: r.ID, Name: r.Name, Prefix: r.Prefix, CreatedAt: r.CreatedAt, LastUsedAt: r.LastUsedAt, RevokedAt: r.RevokedAt})
		}
		return printJSON(out)
	case "revoke":
		n, err := q.RevokeAPIKey(ctx, *id)
		if err != nil {
			return err
		}
		if n == 0 {
			return errors.New("no active key with that id")
		}
		fmt.Println("revoked")
		return nil
	default:
		return fmt.Errorf("unknown apikey action %q", args[0])
	}
}
