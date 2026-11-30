package main

import (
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
		return errors.New("usage: mediactl tenant create|list|set-domains|set-limits")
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
		domains := fs.String("domains", "", "comma-separated hostnames allowed to embed, e.g. myrobo.uz,*.myrobo.uz")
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
	default:
		return fmt.Errorf("unknown tenant action %q", args[0])
	}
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
